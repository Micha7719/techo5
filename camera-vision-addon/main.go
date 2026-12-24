package main

import (
 "context"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
 "log"
 "os"
 "os/signal"
 "strings"
 "syscall"
 "time"
)

const sessionLimit=5*time.Minute
const frameLimit=250*1024
type command struct{
 Call uint64 `json:"call"`
 Name string `json:"command"`
 Args map[string]any `json:"args"`
 From string `json:"from"`
}
type hello struct{
 Addon string `json:"addon"`
 Capabilities []string `json:"capabilities"`
 Device struct{Language string `json:"language"`; Width int `json:"width"`;Height int `json:"height"`} `json:"device"`
 Settings map[string]any `json:"settings"`
}
type session struct{
 id uint64
 camera camera
 ctx context.Context
 cancel context.CancelFunc
 expires time.Time
}
type frameResult struct{ id uint64; data []byte; err error }
type analysisResult struct{ id uint64; text string; image []byte; err error; command command }
type api interface{call(context.Context,string,any,any)error}
type app struct{
 api api
 ctx context.Context
 cfg config
 lang string
 configOK bool
 active *session
 nextID uint64
 visible bool
 muted bool
 muteKnown bool
 busyPreview bool
 frameShown bool
 previous []byte
 analyzing *command
 frames chan frameResult
 answers chan analysisResult
 fetch func(context.Context,camera)(imageFrame,error)
 vision func(context.Context,visionConfig,string,...[]byte)(string,error)
}
// Type returned by the injectable camera fetcher contains precisely the image
// data needed by preview and vision. Nothing is stored on disk.
type imageFrame func(w,h,limit int)([]byte,error)
func fetchFrame(ctx context.Context,c camera)(imageFrame,error){
 im,e:=fetchCamera(ctx,c);if e!=nil{return nil,e}
 return func(w,h,limit int)([]byte,error){return jpegBounded(im,w,h,limit)},nil
}
func newApp(ctx context.Context,d api,lang string)*app{
 return &app{api:d,ctx:ctx,lang:lang,frames:make(chan frameResult,4),answers:make(chan analysisResult,4),
 fetch:fetchFrame,vision:func(c context.Context,v visionConfig,q string,im ...[]byte)(string,error){return v.analyze(c,q,im...)}}
}
func (a *app) tr(de,en string)string{if a.cfg.English{return en};return de}
func (a *app) rpc(op string,args any,out any)error{ctx,cancel:=context.WithTimeout(a.ctx,2*time.Second);defer cancel();return a.api.call(ctx,op,args,out)}
func (a *app) reply(c command,ok bool,msg string){
 if c.Call==0{return}
 limit:=1000;if c.From=="assistant"{limit=4000}
 if e:=a.rpc("command.reply",object{"call":c.Call,"ok":ok,"text":safeText(msg,limit)},nil);e!=nil{log.Print("command reply was not accepted")}
}
func txt(s string,size string)object{return object{"type":"text","text":safeText(s,220),"size":size}}
func button(id,label string)object{return object{"type":"button","id":id,"label":safeText(label,40)}}
func (a *app) scene(children ...object)error{return a.rpc("scene.set",object{"on":"page","scene":object{"type":"column","children":children}},nil)}
func (a *app) menu(status string){
 blocks:=[]object{txt(a.tr("Kamera & KI","Camera & AI"),"title")}
 if status!=""{blocks=append(blocks,txt(status,"body"))}
 for i,c:=range a.cfg.Cameras{blocks=append(blocks,button(fmt.Sprintf("cam_%d",i),c.Name))}
 blocks=append(blocks,txt(a.tr("Vorschau bleibt lokal. Bildanalyse nur auf ausdrückliche Anfrage.","Preview stays local. Images are analyzed only when you explicitly ask."),"small"))
 _=a.scene(blocks...)
}
func (a *app) cameraScene(ready bool)error{
 if a.active==nil{return errors.New("no active camera")}
 children:=[]object{txt(a.active.camera.Name,"title")}
 if ready{children=append(children,object{"type":"image","name":"preview","fit":"contain"})}else{children=append(children,txt(a.tr("Kamerabild wird geladen …","Loading camera …"),"body"))}
 row:=[]object{}
 for i,c:=range a.cfg.Cameras{if c.Name!=a.active.camera.Name{row=append(row,button(fmt.Sprintf("cam_%d",i),c.Name))}}
 row=append(row,button("close",a.tr("Beenden","Close")))
 children=append(children,object{"type":"row","children":row},txt(a.tr("Lokale Vorschau · Bildanalyse auf Sprachwunsch","Local preview · voice-requested analysis"),"small"))
 return a.scene(children...)
}
func (a *app) stop(status string,closePage,keepPrevious bool){
 if a.active!=nil{a.active.cancel();a.active=nil}
 if a.analyzing!=nil{pending:=*a.analyzing;a.analyzing=nil;a.reply(pending,false,a.tr("Bildanalyse abgebrochen.","Image analysis canceled."))}
 a.busyPreview=false;a.frameShown=false
 if !keepPrevious{a.previous=nil}
 // Replace the scene before dropping its image. No stale picture survives.
 a.menu(status);_=a.rpc("image.drop",object{"name":"preview"},nil)
 if closePage{_=a.rpc("screen.close",object{},nil);a.visible=false}
}
func (a *app) start(cam camera)error{
 if !a.configOK{return errors.New(a.tr("Bitte Add-on-Einstellungen prüfen.","Check add-on settings."))}
 if !a.muteKnown||a.muted{return errors.New(a.tr("Kamera bei stummgeschaltetem Mikrofon nicht verfügbar.","Camera unavailable while microphone is muted."))}
 if cam.Internal&&cam.Password==""{return errors.New(a.tr("Bitte internes Kamerapasswort im Add-on hinterlegen und Camera web access aktivieren.","Set the internal camera password and enable Camera web access."))}
 if a.active!=nil&&a.active.camera.Name==cam.Name{return nil}
 if a.active!=nil{a.stop("",false,true)}else{a.previous=nil}
 a.nextID++
 ctx,cancel:=context.WithTimeout(a.ctx,sessionLimit)
 a.active=&session{id:a.nextID,camera:cam,ctx:ctx,cancel:cancel,expires:time.Now().Add(sessionLimit)}
 if e:=a.cameraScene(false);e!=nil{a.stop("",false,false);return e}
 if !a.visible{if e:=a.rpc("screen.open",object{},nil);e!=nil{a.stop("",false,false);return errors.New(a.tr("Das Display kann gerade nicht geöffnet werden.","The display cannot be opened right now."))}}
 return nil
}
func (a *app) preview(){
 if a.active==nil||!a.visible||a.busyPreview||a.muted{return}
 s:=a.active;a.busyPreview=true
 go func(){
  im,e:=a.fetch(s.ctx,s.camera);var data []byte
  if e==nil{data,e=im(960,600,frameLimit)}
  select{case a.frames<-frameResult{s.id,data,e}:case <-s.ctx.Done():}
 }()
}
func (a *app) showFrame(r frameResult){
 if a.active==nil||a.active.id!=r.id{return}
 a.busyPreview=false
 if r.err!=nil{a.stop(r.err.Error(),false,false);return}
 if !a.visible||a.muted{return}
 if e:=a.rpc("image.put",object{"name":"preview","data":base64.StdEncoding.EncodeToString(r.data)},nil);e!=nil{a.stop(a.tr("Vorschau konnte nicht dargestellt werden.","Preview could not be displayed."),false,false);return}
 if !a.frameShown{if e:=a.cameraScene(true);e!=nil{a.stop("",true,false);return};a.frameShown=true}
}
func (a *app) command(c command){
 switch c.Name{
 case "list_cameras":
  var names []string;for _,cam:=range a.cfg.Cameras{names=append(names,cam.Name)}
  a.reply(c,true,a.tr("Konfigurierte Kameras: ","Configured cameras: ")+strings.Join(names,", "))
 case "open_camera","switch_camera":
  cam,ok:=a.cfg.find(get(c.Args,"camera"));if !ok{a.reply(c,false,a.tr("Kamera nicht gefunden; liste konfigurierte Kameras auf.","Camera not found; list configured cameras."));return}
  if e:=a.start(cam);e!=nil{a.reply(c,false,e.Error());return}
  a.reply(c,true,a.tr("Kameravorschau angefordert: ","Camera preview requested: ")+cam.Name)
 case "close_camera":a.stop("",true,false);a.reply(c,true,a.tr("Kamera beendet.","Camera closed."))
 case "inspect","compare":
  // Only a call via TECHO5's native voice-tool interface may send a picture
  // to the configured model. HA/action/physical command buttons cannot.
  if c.From!="assistant"{a.reply(c,false,a.tr("Bildanalyse nur über die native Sprachassistenz.","Image analysis is only available through the native voice assistant."));return}
  if a.analyzing!=nil{a.reply(c,false,a.tr("Eine Analyse läuft bereits.","An analysis is already running."));return}
  if e:=a.cfg.Vision.check();e!=nil{a.reply(c,false,e.Error());return}
  question:=get(c.Args,"question");if question==""{a.reply(c,false,a.tr("Was soll ich am Bild untersuchen?","What should I inspect in the image?"));return}
  if c.Name=="compare"&&len(a.previous)==0{a.reply(c,false,a.tr("Es gibt noch kein vorheriges analysiertes Bild.","There is no previous analyzed image yet."));return}
  name:=get(c.Args,"camera")
  if a.active==nil||name!=""{
   cam,ok:=a.cfg.find(name);if !ok{a.reply(c,false,a.tr("Kamera nicht gefunden.","Camera not found."));return}
   if e:=a.start(cam);e!=nil{a.reply(c,false,e.Error());return}
  }
  if a.active==nil||a.muted||!a.muteKnown{a.reply(c,false,a.tr("Keine aktive Kamera.","No active camera."));return}
  s,v:=a.active,a.cfg.Vision
  a.analyzing=&c
  var previous []byte;if c.Name=="compare"{previous=a.previous}
  go func(){
   ctx,cancel:=context.WithTimeout(s.ctx,64*time.Second);defer cancel()
   im,e:=a.fetch(ctx,s.camera);var data []byte;var result string
   if e==nil{data,e=im(1280,960,600*1024)}
   if e==nil&&ctx.Err()==nil{
    images:=[][]byte{data};if len(previous)>0{images=append([][]byte{previous},data)}
    result,e=a.vision(ctx,v,question,images...)
   }
   if ctx.Err()!=nil{e=ctx.Err()}
   select{case a.answers<-analysisResult{s.id,result,data,e,c}:case <-s.ctx.Done():}
  }()
 default:a.reply(c,false,"Unknown command.")
 }
}
func (a *app) onAnswer(r analysisResult){
 if a.active==nil||a.active.id!=r.id||a.analyzing==nil||a.analyzing.Call!=r.command.Call{return}
 a.analyzing=nil
 if r.err!=nil{a.reply(r.command,false,r.err.Error());return}
 a.previous=r.image
 a.reply(r.command,true,r.text)
}
func (a *app) loadSettings(values map[string]any){
 a.stop("",false,false)
 cfg,e:=settings(values,a.lang);a.cfg=cfg;a.configOK=e==nil
 if e!=nil{a.menu(e.Error())}else{a.menu("")}
}
func (a *app) event(m message){
 switch m.Event{
 case "command":var c command;if json.Unmarshal(m.Data,&c)==nil{a.command(c)}
 case "screen.state":var s struct{On string `json:"on"`;Shown bool `json:"shown"`};if json.Unmarshal(m.Data,&s)==nil&&s.On=="page"{a.visible=s.Shown; if !s.Shown&&a.active!=nil{a.stop("",false,false)};if s.Shown{a.preview()}}
 case "touch":var s struct{ID string `json:"id"`;On string `json:"on"`};if json.Unmarshal(m.Data,&s)==nil&&s.On=="page"{
  if s.ID=="close"{a.stop("",true,false)}else{for i,cam:=range a.cfg.Cameras{if s.ID==fmt.Sprintf("cam_%d",i){if e:=a.start(cam);e!=nil{a.menu(e.Error())};break}}}
 }
 case "back":a.stop("",true,false)
 case "device.state":var s struct{Muted *bool `json:"muted"`};if json.Unmarshal(m.Data,&s)==nil&&s.Muted!=nil{a.muteKnown=true;a.muted=*s.Muted;if a.muted&&a.active!=nil{a.stop(a.tr("Kamera wegen Stummschaltung beendet.","Camera stopped because microphones are muted."),true,false)}}
 case "turn":var t struct{Ended string `json:"ended"`};if json.Unmarshal(m.Data,&t)==nil&&(t.Ended=="canceled"||t.Ended=="error")&&a.active!=nil{a.stop("",true,false)}
 case "settings":var s struct{Values map[string]any `json:"values"`};if json.Unmarshal(m.Data,&s)==nil{a.loadSettings(s.Values)}
 case "settings.test":var s struct{Call uint64 `json:"call"`;Values map[string]any `json:"values"`};if json.Unmarshal(m.Data,&s)==nil{
  cfg,e:=settings(s.Values,a.lang);if e==nil{e=cfg.Vision.check()};msg:=a.tr("Einstellungen gültig. Kein Bild übertragen.","Settings valid. No image transmitted.");if e!=nil{msg=e.Error()};_=a.rpc("settings.reply",object{"call":s.Call,"ok":e==nil,"text":safeText(msg,190)},nil)
 }
 case "shutdown":if a.active!=nil{a.active.cancel()}
 }
}
func (a *app) tick(){
 if a.active!=nil&&(time.Now().After(a.active.expires)||a.active.ctx.Err()!=nil){a.stop(a.tr("Kamerasitzung abgelaufen.","Camera session expired."),true,false)}
 a.preview()
}
func run(ctx context.Context,path string)error{
 d,e:=connect(ctx,path);if e!=nil{return e};defer d.close()
 a:=newApp(ctx,d,"de")
 var h hello;if e:=a.rpc("hello",object{"api":1},&h);e!=nil{return e}
 for _,required:=range []string{"commands","assistant","screen","settings","device.state"}{
  have:=false;for _,c:=range h.Capabilities{if c==required{have=true}}
  if !have{return errors.New("required add-on capability is missing: "+required)}
 }
 if h.Device.Width==0||h.Device.Height==0{return errors.New("camera preview needs a screen")}
 a.lang=h.Device.Language
 var s struct{Muted *bool `json:"muted"`};if e:=a.rpc("device.status",object{},&s);e==nil&&s.Muted!=nil{a.muteKnown=true;a.muted=*s.Muted}
 a.loadSettings(h.Settings)
 ticker:=time.NewTicker(time.Second);defer ticker.Stop()
 defer func(){if a.active!=nil{a.active.cancel()}}()
 for{select{
 case <-ctx.Done():return nil
 case <-d.done:return errors.New("device connection closed")
 case m:=<-d.events:a.event(m)
 case r:=<-a.frames:a.showFrame(r)
 case r:=<-a.answers:a.onAnswer(r)
 case <-ticker.C:a.tick()
 }}
}
func main(){
 ctx,cancel:=signal.NotifyContext(context.Background(),os.Interrupt,syscall.SIGTERM);defer cancel()
 path:=os.Getenv("TECHO5_ADDON_API");if path==""{log.Fatal("TECHO5_ADDON_API missing")}
 // The daemon supervises the add-on. Exit rather than keep a camera session
 // across a lost connection, and let the supervisor restart it fresh.
 if e:=run(ctx,path);e!=nil{log.Fatal(e)}
}
