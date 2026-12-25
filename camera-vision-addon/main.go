package main

import (
 "bytes"
 "context"
 "encoding/json"
 "errors"
 "image/jpeg"
 "log"
 "os"
 "os/signal"
 "strings"
 "syscall"
 "time"
)

const sessionLimit=5*time.Minute

type command struct{
 Call uint64 `json:"call"`
 Name string `json:"command"`
 Args map[string]any `json:"args"`
 From string `json:"from"`
}
type hello struct{
 Capabilities []string `json:"capabilities"`
 Device struct{Language string `json:"language"`;Width int `json:"width"`;Height int `json:"height"`} `json:"device"`
 Settings map[string]any `json:"settings"`
}
type session struct{
 id uint64
 camera camera
 ctx context.Context
 cancel context.CancelFunc
 expires time.Time
}
// Cache only within a known voice turn, never between user questions.
type analysisKey struct{ kind, camera, question string }
type analysisResult struct{ id uint64; text string; image []byte; err error; command command; turn uint64; key analysisKey }
const maxTurnResults=8
func questionKey(q string)string{return strings.TrimRight(strings.Join(strings.Fields(strings.ToLower(q))," ")," ?!.")}
type api interface{call(context.Context,string,any,any)error}
type app struct{
 api api
 ctx context.Context
 cfg config
 lang string
 active *session
 nextID uint64
 muted bool
 muteKnown bool
 previous []byte
 analyzing *command
 voicePhase string
 voiceTurn uint64
 turnResults map[analysisKey]string
 answers chan analysisResult
 vision func(context.Context,visionConfig,string,...[]byte)(string,error)
}
func newApp(ctx context.Context,d api,lang string)*app{
 return &app{api:d,ctx:ctx,lang:lang,cfg:settings(nil,lang),answers:make(chan analysisResult,4),
 vision:func(c context.Context,v visionConfig,q string,im ...[]byte)(string,error){return v.analyze(c,q,im...)}}
}
func (a *app) tr(de,en string)string{if a.cfg.English{return en};return de}
func (a *app) rpc(op string,args any,out any)error{ctx,cancel:=context.WithTimeout(a.ctx,3*time.Second);defer cancel();return a.api.call(ctx,op,args,out)}
func (a *app) reply(c command,ok bool,msg string,listen bool){
 if c.Call==0{return}
 limit:=1000;if c.From=="assistant"{limit=4000}
 args:=object{"call":c.Call,"ok":ok,"text":safeText(msg,limit)}
 // The firmware controls consent, actual duration, mute/DND, cancellation and session limits.
 // No microphone access or additional voice stream belongs to this add-on.
 if listen&&c.From=="assistant"&&a.active!=nil&&a.muteKnown&&!a.muted&&a.active.ctx.Err()==nil{args["listen_seconds"]=a.cfg.Listen}
 if e:=a.rpc("command.reply",args,nil);e!=nil{log.Print("command reply was not accepted")}
}
func (a *app) cameraError(e error)string{return cameraErrorText(e,a.cfg.English)}
func cameraErrorText(e error,english bool)string{
 tr:=func(de,en string)string{if english{return en};return de}
 switch{
 case hasCode(e,"busy"):return tr("Kamera gerade nicht verfügbar: Display belegt oder keine aktuelle Anforderung.","Camera busy: screen occupied or no current user request.")
 case hasCode(e,"not_found"),hasCode(e,"denied"):return tr("Kamera nicht freigegeben. Prüfe die Kamerafreigaben des Add-ons in TECHO5.","Camera not allowed. Check the add-on’s camera permissions in TECHO5.")
 case hasCode(e,"unavailable"):return tr("Kein Livebild (Kamera noch nicht bereit, stummgeschaltet oder verdeckt).","No live picture (camera not ready, muted or covered).")
 case hasCode(e,"rate_limited"):return tr("Kamera kurz warten lassen, dann erneut versuchen.","Please wait a moment before using the camera again.")
 default:return tr("Kameraschnittstelle nicht erreichbar.","Camera interface unavailable.")
 }
}
func (a *app) cameras()([]camera,error){
 var r cameraList
 if e:=a.rpc("camera.list",object{},&r);e!=nil{return nil,e}
 return r.Cameras,nil
}
func (a *app) names(cams []camera)string{
 if len(cams)==0{return a.tr("Keine Kameras freigegeben. Bitte in der TECHO5-Setup-Seite die gewünschten Kameras für das Add-on aktivieren.","No cameras allowed. Enable the cameras on the TECHO5 setup page.")}
 var names []string;for _,c:=range cams{names=append(names,safeText(c.Name,160))}
 return a.tr("Freigegebene Kameras: ","Allowed cameras: ")+strings.Join(names,", ")
}
func norm(s string)string{return strings.ToLower(strings.TrimSpace(s))}
func internalName(s string)bool{
 switch norm(s){case "this device","dieses gerät","internal camera","interne kamera","built-in camera","eingebaute kamera":return true};return false
}
func internalAlias(s string)bool{
 return internalName(s)||norm(s)=="internal"||norm(s)=="intern"||norm(s)=="built-in"
}
// There is no source-type field in camera.list. Never pick an arbitrary external
// camera for an explicit internal-camera request. Ambiguous names need a choice.
func (a *app) find(cams []camera,query string)(camera,bool){
 q:=norm(query)
 if q==""&&a.active!=nil{for _,c:=range cams{if c.ID==a.active.camera.ID{return c,true}}}
 for _,c:=range cams{if q!=""&&q==norm(c.ID){return c,true}}
 var matches []camera
 for _,c:=range cams{if (q!=""&&q==norm(c.Name))||((q==""||internalAlias(q))&&internalName(c.Name)){matches=append(matches,c)}}
 if len(matches)==1{return matches[0],true}
 if len(matches)==0&&q==""&&len(cams)==1{return cams[0],true}
 return camera{},false
}
func (a *app) choose(name string)(camera,string){
 cams,e:=a.cameras();if e!=nil{return camera{},a.cameraError(e)}
 if cam,ok:=a.find(cams,name);ok{return cam,""}
 if len(cams)==0{return camera{},a.names(cams)}
 return camera{},a.tr("Welche Kamera meinst du? ","Which camera do you mean? ")+a.names(cams)
}
func (a *app) clear(keepPrevious bool){
 a.turnResults=nil
 if a.active!=nil{a.active.cancel();a.active=nil}
 if a.analyzing!=nil{pending:=*a.analyzing;a.analyzing=nil;a.reply(pending,false,a.tr("Bildanalyse abgebrochen.","Image analysis canceled."),false)}
 if !keepPrevious{a.previous=nil}
}
func (a *app) stop()error{
 a.clear(false)
 // The native API closes ONLY our own view; safe even after native preemption.
 return a.rpc("camera.close",object{},nil)
}
func (a *app) start(cam camera)error{
 if !a.muteKnown||a.muted{return errors.New(a.tr("Bitte hebe zuerst die Stummschaltung auf.","Please unmute the device first."))}
 if a.active!=nil&&a.active.camera.ID==cam.ID&&a.active.ctx.Err()==nil{return nil}
 // Do not tear down the old preview before a successful switch. The native
 // viewer performs the switch and checks the user's per-camera permission.
 if e:=a.rpc("camera.open",object{"camera":cam.ID,"seconds":int(sessionLimit/time.Second)},nil);e!=nil{return errors.New(a.cameraError(e))}
 keep:=a.active!=nil&&a.active.ctx.Err()==nil
 a.clear(keep)
 a.nextID++
 ctx,cancel:=context.WithTimeout(a.ctx,sessionLimit)
 a.active=&session{id:a.nextID,camera:cam,ctx:ctx,cancel:cancel,expires:time.Now().Add(sessionLimit)}
 return nil
}
// Obtain a single still from the currently displayed camera. When a new view
// is loading it may have no image yet; retry only transient unavailable/rate limits.
// Never fall back to another source or take frames on a timer.
func (a *app) capture(ctx context.Context,s *session,english bool)([]byte,error){
 tr:=func(de,en string)string{if english{return en};return de}
 deadline:=time.Now().Add(5*time.Second)
 for{
  if ctx.Err()!=nil{return nil,ctx.Err()}
  var st cameraStill
  rpcCtx,cancel:=context.WithTimeout(ctx,2*time.Second)
  e:=a.api.call(rpcCtx,"camera.still",object{},&st);cancel()
  if e==nil{
   if st.Camera!=s.camera.ID{return nil,errors.New(tr("Kamera wurde gewechselt; bitte erneut fragen.","Camera changed; please ask again."))}
   if len(st.JPEG)==0||len(st.JPEG)>maxStill{return nil,errors.New(tr("Ungültiges Kamerabild.","Invalid camera picture."))}
   cfg,e:=jpeg.DecodeConfig(bytes.NewReader(st.JPEG))
   if e!=nil||cfg.Width!=st.Width||cfg.Height!=st.Height||cfg.Width<1||cfg.Height<1||cfg.Width>4096||cfg.Height>4096{return nil,errors.New(tr("Ungültiges Kamerabild.","Invalid camera picture."))}
   if ctx.Err()!=nil{return nil,ctx.Err()};return st.JPEG,nil
  }
  if (!hasCode(e,"unavailable")&&!hasCode(e,"rate_limited"))||time.Now().After(deadline){return nil,errors.New(cameraErrorText(e,english))}
  timer:=time.NewTimer(time.Second);select{case <-ctx.Done():timer.Stop();return nil,ctx.Err();case <-timer.C:}
 }
}
func (a *app) command(c command){
 switch c.Name{
 case "list_cameras":
  cams,e:=a.cameras();if e!=nil{a.reply(c,false,a.cameraError(e),a.active!=nil);return}
  a.reply(c,true,a.names(cams),a.active!=nil)
 case "open_camera","switch_camera":
  name:=get(c.Args,"camera");if c.Name=="switch_camera"&&name==""{a.reply(c,false,a.tr("Welche Kamera?","Which camera?"),a.active!=nil);return}
  cam,msg:=a.choose(name);if msg!=""{a.reply(c,false,msg,a.active!=nil);return}
  if e:=a.start(cam);e!=nil{a.reply(c,false,e.Error(),a.active!=nil);return}
  a.reply(c,true,a.tr("Livebild geöffnet: ","Live camera opened: ")+cam.Name+a.tr(". Sag mir, was ich anschauen soll.",". Tell me what you would like me to look at."),true)
 case "continue_camera":
  // Only for an already active camera session. No image, no new view.
  if c.From!="assistant"||a.active==nil||a.active.ctx.Err()!=nil||!a.muteKnown||a.muted{a.reply(c,false,a.tr("Keine aktive Kamerasitzung.","No active camera session."),false);return}
  a.reply(c,true,a.tr("Kamerasitzung aktiv. Beantworte die Frage normal; keine neue Bildaufnahme nötig.","Camera session active. Answer normally; no new picture needed."),true)
 case "close_camera":
  if e:=a.stop();e!=nil{a.reply(c,false,a.tr("Sitzung beendet; bitte die Kameraansicht am Display schließen.","Session ended; please close the camera viewer on the display."),false);return}
  a.reply(c,true,a.tr("Kamera beendet.","Camera closed."),false)
 case "inspect","compare":
  requestStarted:=time.Now()
  if c.From!="assistant"{a.reply(c,false,a.tr("Bildanalyse nur über die native Sprachassistenz.","Image analysis is only available through the native voice assistant."),false);return}
  if e:=a.cfg.Vision.check();e!=nil{a.reply(c,false,e.Error(),a.active!=nil);return}
  question:=get(c.Args,"question");if question==""{a.reply(c,false,a.tr("Was soll ich am Bild untersuchen?","What should I inspect in the image?"),a.active!=nil);return}
  if c.Name=="compare"&&len(a.previous)==0{a.reply(c,false,a.tr("Es gibt noch kein vorheriges analysiertes Bild.","There is no previous analyzed image yet."),a.active!=nil);return}
  if a.analyzing!=nil{a.reply(c,false,a.tr("Eine Analyse läuft bereits.","An analysis is already running."),a.active!=nil);return}
  name:=get(c.Args,"camera")
  if a.active==nil||name!=""{
   cam,msg:=a.choose(name);if msg!=""{a.reply(c,false,msg,a.active!=nil);return}
   if e:=a.start(cam);e!=nil{a.reply(c,false,e.Error(),a.active!=nil);return}
  }
  if a.active==nil||a.muted||!a.muteKnown||a.active.ctx.Err()!=nil{a.reply(c,false,a.tr("Keine aktive Kamera.","No active camera."),false);return}
  s,v,english:=a.active,a.cfg.Vision,a.cfg.English
  key:=analysisKey{c.Name,s.camera.ID,questionKey(question)}
  turn:=a.voiceTurn
  if a.voicePhase=="idle"||a.voicePhase==""{turn=0}
  if turn!=0{
   if prior,ok:=a.turnResults[key];ok{
    log.Print("vision duplicate within voice turn: reused successful result; no image captured or sent")
    a.reply(c,true,prior,true);return
   }
  }
  budget:=a.cfg.AnalysisTimeout-time.Since(requestStarted)
  timeoutMessage:=a.tr("Bildanalyse dauerte zu lange. Bitte erneut fragen oder ein schnelleres Vision-Modell wählen.","Image analysis took too long. Ask again or choose a faster vision model.")
  if budget<=0{a.reply(c,false,timeoutMessage,true);return}
  a.analyzing=&c
  var previous []byte;if c.Name=="compare"{previous=a.previous}
  go func(){
   ctx,cancel:=context.WithTimeout(s.ctx,budget);defer cancel()
   start:=time.Now();data,e:=a.capture(ctx,s,english);var result string
   log.Printf("vision capture success=%t elapsed_ms=%d",e==nil,time.Since(start).Milliseconds())
   if e==nil&&ctx.Err()==nil{
    images:=[][]byte{data};if len(previous)>0{images=[][]byte{previous,data}}
    start=time.Now();result,e=a.vision(ctx,v,question,images...)
    log.Printf("vision provider=%s success=%t elapsed_ms=%d",v.Provider,e==nil,time.Since(start).Milliseconds())
   }
   if ctx.Err()==context.DeadlineExceeded{
    log.Print("vision analysis deadline exceeded")
    e=errors.New(timeoutMessage)
   }else if ctx.Err()!=nil{e=ctx.Err()}
   select{case a.answers<-analysisResult{s.id,result,data,e,c,turn,key}:case <-s.ctx.Done():}
  }()
 default:a.reply(c,false,"Unknown command.",false)
 }
}
func (a *app) onAnswer(r analysisResult){
 if a.active==nil||a.active.id!=r.id||a.analyzing==nil||a.analyzing.Call!=r.command.Call||a.active.ctx.Err()!=nil{return}
 a.analyzing=nil
 if r.err!=nil{a.reply(r.command,false,r.err.Error(),true);return}
 a.previous=r.image
 if r.turn!=0&&r.turn==a.voiceTurn&&a.voicePhase!="idle"&&a.voicePhase!=""{
  if a.turnResults==nil{a.turnResults=make(map[analysisKey]string)}
  if len(a.turnResults)<maxTurnResults{a.turnResults[r.key]=r.text}
 }
 a.reply(r.command,true,r.text,true)
}
func (a *app) event(m message){
 switch m.Event{
 case "command":var c command;if json.Unmarshal(m.Data,&c)==nil{a.command(c)}
 case "camera.state":
  var s cameraState
  if json.Unmarshal(m.Data,&s)==nil&&a.active!=nil&&!s.Open&&s.Camera==a.active.camera.ID{a.clear(false)}
  // An open event is informational. It must never resurrect a closed session.
 case "device.state":
  var s struct{Muted *bool `json:"muted"`};if json.Unmarshal(m.Data,&s)==nil&&s.Muted!=nil{a.muteKnown=true;a.muted=*s.Muted;if a.muted&&a.active!=nil{_=a.stop()}}
 case "voice":
  var st struct{State string `json:"state"`}
  if json.Unmarshal(m.Data,&st)==nil{
   if st.State=="listening"&&a.voicePhase!="listening"{a.voiceTurn++;a.turnResults=nil}
   if st.State=="idle"{a.turnResults=nil}
   a.voicePhase=st.State
  }
 case "turn":
  var t struct{Ended string `json:"ended"`};if json.Unmarshal(m.Data,&t)==nil&&(t.Ended=="canceled"||t.Ended=="error")&&a.active!=nil{_=a.stop()}
 case "settings":
  var s struct{Values map[string]any `json:"values"`};if json.Unmarshal(m.Data,&s)==nil{if a.active!=nil{_=a.stop()};a.cfg=settings(s.Values,a.lang)}
 case "settings.test":
  var s struct{Call uint64 `json:"call"`;Values map[string]any `json:"values"`};if json.Unmarshal(m.Data,&s)==nil{
   cfg:=settings(s.Values,a.lang);e:=cfg.Vision.check();msg:=a.tr("Einstellungen gültig. Kein Bild übertragen.","Settings valid. No image transmitted.");if e!=nil{msg=e.Error()};_=a.rpc("settings.reply",object{"call":s.Call,"ok":e==nil,"text":safeText(msg,190)},nil)
  }
 case "shutdown":if a.active!=nil{a.active.cancel()};a.previous=nil
 }
}
func (a *app) tick(){if a.active!=nil&&(time.Now().After(a.active.expires)||a.active.ctx.Err()!=nil){_=a.stop()}}
func run(ctx context.Context,path string)error{
 d,e:=connect(ctx,path);if e!=nil{return e};defer d.close()
 a:=newApp(ctx,d,"de")
 var h hello;if e:=a.rpc("hello",object{"api":1},&h);e!=nil{return e}
 for _,required:=range []string{"commands","assistant","settings","camera.view","listen.longer","device.state","voice.events"}{
  have:=false;for _,c:=range h.Capabilities{if c==required{have=true}}
  if !have{return errors.New("required add-on capability is missing: "+required)}
 }
 if h.Device.Width==0||h.Device.Height==0{return errors.New("camera viewer needs a screen")}
 a.lang=h.Device.Language;a.cfg=settings(h.Settings,a.lang)
 var s struct{Muted *bool `json:"muted"`};if e:=a.rpc("device.status",object{},&s);e==nil&&s.Muted!=nil{a.muteKnown=true;a.muted=*s.Muted}
 ticker:=time.NewTicker(time.Second);defer ticker.Stop()
 defer func(){if a.active!=nil{a.active.cancel()}}()
 for{
  // Drain device events ahead of completed analyses when already queued: a
  // native close/preemption must invalidate an answer before we publish it.
  select{case m:=<-d.events:a.event(m);continue;default:}
  select{
  case <-ctx.Done():return nil
  case <-d.done:return errors.New("device connection closed")
  case m:=<-d.events:a.event(m)
  case r:=<-a.answers:a.onAnswer(r)
  case <-ticker.C:a.tick()
  }
 }
}
func main(){
 ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()
 path:=os.Getenv("TECHO5_ADDON_API");if path==""{log.Fatal("TECHO5_ADDON_API missing")}
 if e:=run(ctx,path);e!=nil{log.Fatal(e)}
}
