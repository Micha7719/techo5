package main

import (
 "bytes"
 "context"
 "encoding/binary"
 "encoding/json"
 "fmt"
 "image"
 "image/color"
 "image/jpeg"
 "io"
 "net"
 "net/http"
 "net/http/httptest"
 "strings"
 "sync"
 "sync/atomic"
 "testing"
 "time"
)

func tinyJPEG()[]byte{im:=image.NewRGBA(image.Rect(0,0,20,20));im.Set(2,2,color.RGBA{255,0,0,255});var b bytes.Buffer;_ = jpeg.Encode(&b,im,nil);return b.Bytes()}
func TestVisionFormatsAndComparison(t *testing.T){
 for _,provider:=range []string{"openai","gemini","anthropic"}{t.Run(provider,func(t *testing.T){
  var called atomic.Int32
  server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
   called.Add(1);b,_:=io.ReadAll(r.Body)
   if !bytes.Contains(b,[]byte("Vergleiche")){t.Error("missing question")}
   if bytes.Count(b,[]byte("aW1hZ2U="))!=2{t.Error("expected exactly two encoded images")}
   if bytes.Contains(b,[]byte("secret-key")){t.Error("key in body")}
   w.Header().Set("Content-Type","application/json")
   switch provider{
   case "openai":if r.Header.Get("Authorization")!="Bearer secret-key"{t.Error("missing bearer")};fmt.Fprint(w,`{"choices":[{"message":{"content":"Größer."}}]}`)
   case "gemini":if r.Header.Get("x-goog-api-key")!="secret-key"||r.URL.Path!="/models/test:generateContent"{t.Error("wrong Gemini request")};fmt.Fprint(w,`{"candidates":[{"content":{"parts":[{"text":"private thought","thought":true},{"text":"Größer."}]}}]}`)
   case "anthropic":if r.Header.Get("x-api-key")!="secret-key"{t.Error("missing key")};fmt.Fprint(w,`{"content":[{"type":"text","text":"Größer."}]}`)
   }
  }));defer server.Close()
  endpoint:=server.URL;if provider=="gemini"{endpoint+="/models/{model}:generateContent"}
  v:=visionConfig{provider,endpoint,"test","secret-key"}
  s,e:=v.analyze(context.Background(),"Vergleiche",[]byte("image"),[]byte("image"));if e!=nil||!strings.Contains(s,"Größer.")||strings.Contains(s,"private thought")||called.Load()!=1{t.Fatalf("%v %q",e,s)}
 })}
}
func TestVisionRedirectDenied(t *testing.T){
 var target atomic.Int32
 s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){if r.URL.Path=="/target"{target.Add(1);return};http.Redirect(w,r,"/target",307)}));defer s.Close()
 v:=visionConfig{"openai",s.URL,"test","key"}
 if _,e:=v.analyze(context.Background(),"look",tinyJPEG());e==nil||target.Load()!=0{t.Fatal("vision redirect accepted")}
}
type record struct{op string;args any}
type dummy struct{
 mu sync.Mutex
 records []record
 cams []camera
 up string
 stillErr error
 openErr error
 wrongStill bool
}
func (d *dummy)call(ctx context.Context,op string,args any,out any)error{
 d.mu.Lock();defer d.mu.Unlock()
 if ctx.Err()!=nil{return ctx.Err()}
 d.records=append(d.records,record{op,args})
 switch op{
 case "camera.list":out.(*cameraList).Cameras=append([]camera(nil),d.cams...)
 case "camera.open":if d.openErr!=nil{return d.openErr};d.up=args.(object)["camera"].(string)
 case "camera.close":d.up=""
 case "camera.still":if d.stillErr!=nil{return d.stillErr};if d.up==""{return &daemonError{op,"unavailable"}};id:=d.up;if d.wrongStill{id="wrong"};*out.(*cameraStill)=cameraStill{id,20,20,tinyJPEG()}
 }
 return nil
}
func (d *dummy)count(op string)int{d.mu.Lock();defer d.mu.Unlock();n:=0;for _,r:=range d.records{if r.op==op{n++}};return n}
func (d *dummy)lastReply()object{d.mu.Lock();defer d.mu.Unlock();for i:=len(d.records)-1;i>=0;i--{if d.records[i].op=="command.reply"{return d.records[i].args.(object)}};return nil}
func configuredApp(t *testing.T)(*app,*dummy,*atomic.Int32){
 ctx,cancel:=context.WithCancel(context.Background());t.Cleanup(cancel)
 d:=&dummy{cams:[]camera{{"cam-internal","Dieses Gerät"},{"cam-printer","Drucker"}}};a:=newApp(ctx,d,"de")
 a.cfg.Vision=visionConfig{"openai","https://example.com/v1/chat/completions","test",""};a.muteKnown=true
 var calls atomic.Int32
 a.vision=func(_ context.Context,_ visionConfig,q string,im ...[]byte)(string,error){calls.Add(int32(len(im)));return "Bildbeobachtung: "+q,nil}
 return a,d,&calls
}
func ev(name string,v any)message{b,_:=json.Marshal(v);return message{Event:name,Data:b}}
func answer(t *testing.T,a *app){t.Helper();select{case r:=<-a.answers:a.onAnswer(r);case <-time.After(2*time.Second):t.Fatal("analysis not completed")}}
func TestCameraLifecycle(t *testing.T){
 a,d,calls:=configuredApp(t)
 a.command(command{1,"open_camera",nil,"assistant"})
 if a.active==nil||a.active.camera.ID!="cam-internal"||d.count("camera.open")!=1||calls.Load()!=0||d.count("camera.still")!=0||d.lastReply()["listen_seconds"]!=90{t.Fatal("native preview or follow-up failed")}
 a.tick();a.event(ev("camera.state",cameraState{Open:true,Camera:"cam-internal"}))
 if calls.Load()!=0||d.count("camera.still")!=0||d.count("image.put")!=0{t.Fatal("preview incorrectly analyzed or polled")}
 a.command(command{2,"inspect",object{"question":"Was ist das?"},"action"})
 if calls.Load()!=0||d.count("camera.still")!=0||d.lastReply()["ok"]!=false{t.Fatal("non-assistant image request accepted")}
 a.command(command{3,"inspect",object{"question":"Was ist das?"},"assistant"});answer(t,a)
 if calls.Load()!=1||d.count("camera.still")!=1||len(a.previous)==0||d.lastReply()["ok"]!=true||d.lastReply()["listen_seconds"]!=90{t.Fatal("inspection failed")}
 a.command(command{4,"switch_camera",object{"camera":"Drucker"},"assistant"})
 if a.active.camera.ID!="cam-printer"||calls.Load()!=1||len(a.previous)==0||d.count("camera.close")!=0||d.lastReply()["listen_seconds"]!=90{t.Fatal("switch failed or forgot comparison")}
 a.event(ev("camera.state",cameraState{Camera:"cam-internal",Why:"replaced"}))
 if a.active==nil{t.Fatal("old-camera event canceled new camera")}
 a.command(command{5,"compare",object{"question":"Vergleiche"},"assistant"});answer(t,a)
 if calls.Load()!=3||d.count("camera.still")!=2{t.Fatal("comparison must send exactly two images with one fresh capture")}
 a.event(ev("device.state",object{"muted":true}))
 if a.active!=nil||a.previous!=nil||d.count("camera.close")==0{t.Fatal("mute did not close and forget")}
 a.command(command{6,"open_camera",nil,"assistant"})
 if a.active!=nil||d.lastReply()["ok"]!=false{t.Fatal("opened while muted")}
}
func TestCloseCancelsAnalysis(t *testing.T){
 for _,why:=range []string{"closed","time","replaced","stopped","addon"}{t.Run(why,func(t *testing.T){
 a,d,_:=configuredApp(t);a.command(command{1,"open_camera",nil,"assistant"})
 started:=make(chan struct{});canceled:=make(chan struct{})
 a.vision=func(ctx context.Context,_ visionConfig,_ string,_ ...[]byte)(string,error){close(started);<-ctx.Done();close(canceled);return "late",ctx.Err()}
 a.command(command{2,"inspect",object{"question":"look"},"assistant"})
 select{case <-started:case <-time.After(time.Second):t.Fatal("not started")}
 a.event(ev("camera.state",cameraState{Camera:"cam-internal",Why:why}))
 select{case <-canceled:case <-time.After(time.Second):t.Fatal("not canceled")}
 if a.active!=nil||a.previous!=nil||d.lastReply()["ok"]!=false||d.lastReply()["listen_seconds"]!=nil{t.Fatal("native close did not cancel")}
 a.onAnswer(analysisResult{id:1,text:"late",command:command{Call:2}})
 a.event(ev("camera.state",cameraState{Open:true,Camera:"cam-internal"}))
 if d.lastReply()["ok"]!=false||a.active!=nil{t.Fatal("late result or event resurrected canceled conversation")}
 })}
}
func TestPermissionsAndAmbiguity(t *testing.T){
 a,d,calls:=configuredApp(t);d.cams=nil
 a.command(command{1,"open_camera",nil,"assistant"})
 if a.active!=nil||d.count("camera.open")!=0||d.lastReply()["listen_seconds"]!=nil{t.Fatal("opened unapproved camera")}
 d.cams=[]camera{{"cam-a","Garden"},{"cam-b","Front door"}}
 a.command(command{2,"open_camera",nil,"assistant"})
 if a.active!=nil||d.count("camera.open")!=0{t.Fatal("guessed ambiguous camera")}
 a.command(command{3,"open_camera",object{"camera":"internal"},"assistant"})
 if a.active!=nil||d.count("camera.open")!=0{t.Fatal("guessed internal camera")}
 a.command(command{4,"open_camera",object{"camera":"Garden"},"assistant"})
 d.openErr=&daemonError{"camera.open","denied"}
 a.command(command{5,"switch_camera",object{"camera":"Front door"},"assistant"})
 if a.active==nil||a.active.camera.ID!="cam-a"||d.lastReply()["ok"]!=false{t.Fatal("denied switch changed current session")}
 d.wrongStill=true
 a.command(command{6,"inspect",object{"question":"what?"},"assistant"});answer(t,a)
 if calls.Load()!=0||d.lastReply()["ok"]!=false{t.Fatal("sent a still from another camera")}
 a.command(command{7,"close_camera",nil,"assistant"})
 if a.active!=nil||d.lastReply()["listen_seconds"]!=nil{t.Fatal("close requested listening")}
}
func TestListenAndExpiry(t *testing.T){
 a,d,_:=configuredApp(t);a.cfg.Listen=45
 a.command(command{1,"open_camera",nil,"action"})
 if a.active==nil||d.lastReply()["listen_seconds"]!=nil{t.Fatal("non-assistant got longer listening")}
 a.command(command{2,"list_cameras",nil,"assistant"})
 if d.lastReply()["listen_seconds"]!=45{t.Fatal("setting ignored")}
 a.active.expires=time.Now().Add(-time.Second);a.tick()
 if a.active!=nil||d.count("camera.close")!=1{t.Fatal("expired view not closed")}
}
func TestSettingsChangeAndStoppedTurn(t *testing.T){
 a,d,_:=configuredApp(t);a.command(command{1,"open_camera",nil,"assistant"})
 a.event(ev("settings",object{"values":object{"listen_seconds":float64(60)}}))
 if a.active!=nil||a.cfg.Listen!=60||d.count("camera.close")!=1{t.Fatal("settings did not end session")}
 a.command(command{2,"open_camera",nil,"assistant"});a.event(ev("turn",object{"ended":"canceled","reason":"stopped"}))
 if a.active!=nil||d.count("camera.close")!=2{t.Fatal("stopped voice turn did not end preview")}
}
func TestRPCFraming(t *testing.T){
 c,s:=net.Pipe();defer s.Close();d:=&daemon{conn:c,pending:map[uint64]chan message{},events:make(chan message,128),done:make(chan struct{})};defer d.close();go d.read()
 go func(){var h [4]byte;_,_=io.ReadFull(s,h[:]);b:=make([]byte,binary.BigEndian.Uint32(h[:]));_,_=io.ReadFull(s,b);var req struct{ID uint64 `json:"id"`;Op string `json:"op"`};_=json.Unmarshal(b,&req)
  for _,m:=range []object{{"event":"command","data":object{"call":5,"command":"list_cameras","from":"assistant"}},{"id":req.ID,"ok":true,"result":object{"accepted":true}}}{
   bb,_:=json.Marshal(m);binary.BigEndian.PutUint32(h[:],uint32(len(bb)));_,_=s.Write(h[:]);_,_=s.Write(bb)
  }
 }()
 ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
 var out struct{Accepted bool `json:"accepted"`};if e:=d.call(ctx,"hello",object{"api":1},&out);e!=nil||!out.Accepted{t.Fatalf("rpc failed %v",e)}
 select{case m:=<-d.events:if m.Event!="command"{t.Fatal("event missing")};case <-ctx.Done():t.Fatal("event lost")}
}

// Native voice events mark a user turn, not the whole realtime session. A second
// model call in that turn is not permission to capture/upload the same scene twice.
func beginVoice(a *app){a.event(ev("voice",object{"state":"listening"}));a.event(ev("voice",object{"state":"thinking"}))}
func TestDuplicateWithinVoiceTurn(t *testing.T){
 a,d,calls:=configuredApp(t);beginVoice(a)
 ask:=func(call uint64,q string){a.command(command{call,"inspect",object{"question":q},"assistant"})}
 ask(1,"Was halte ich jetzt in der Hand?");answer(t,a)
 first:=d.lastReply()["text"]
 ask(2,"  WAS halte  ich jetzt in der Hand ! ")
 if calls.Load()!=1||d.count("camera.still")!=1||d.lastReply()["call"]!=uint64(2)||d.lastReply()["text"]!=first||d.lastReply()["ok"]!=true||d.lastReply()["listen_seconds"]!=90{t.Fatal("same-turn duplicate did not reuse successful result")}
 a.event(ev("voice",object{"state":"replying"}));a.event(ev("voice",object{"state":"idle"}));beginVoice(a)
 ask(3,"Was halte ich jetzt in der Hand?");answer(t,a)
 if calls.Load()!=2||d.count("camera.still")!=2{t.Fatal("new user turn used stale image")}
 a.command(command{4,"switch_camera",object{"camera":"Drucker"},"assistant"})
 ask(5,"Was halte ich jetzt in der Hand?");answer(t,a)
 if calls.Load()!=3||d.count("camera.still")!=3{t.Fatal("camera change reused old result")}
 a.command(command{6,"close_camera",nil,"assistant"})
 if len(a.turnResults)!=0||a.previous!=nil{t.Fatal("close retained images or cache")}
}
func TestFailedAnalysisCanBeRetried(t *testing.T){
 a,d,_:=configuredApp(t);beginVoice(a)
 var calls atomic.Int32
 a.vision=func(_ context.Context,_ visionConfig,q string,im ...[]byte)(string,error){if calls.Add(1)==1{return "",fmt.Errorf("HTTP 429")};return "Neue Analyse",nil}
 for i:=uint64(1);i<=2;i++{a.command(command{i,"inspect",object{"question":"Was ist das?"},"assistant"});answer(t,a)}
 if calls.Load()!=2||d.count("camera.still")!=2||d.lastReply()["ok"]!=true{t.Fatal("failed result incorrectly cached")}
}
func TestFollowupWithoutImage(t *testing.T){
 a,d,calls:=configuredApp(t)
 a.command(command{1,"continue_camera",nil,"assistant"})
 if a.active!=nil||d.lastReply()["ok"]!=false||d.lastReply()["listen_seconds"]!=nil{t.Fatal("continue started a session")}
 a.command(command{2,"open_camera",nil,"assistant"})
 a.command(command{3,"continue_camera",nil,"assistant"})
 if d.lastReply()["ok"]!=true||d.lastReply()["listen_seconds"]!=90||d.count("camera.open")!=1||d.count("camera.still")!=0||calls.Load()!=0{t.Fatal("continue did not renew without capture")}
 a.command(command{4,"continue_camera",nil,"action"})
 if d.lastReply()["ok"]!=false||d.lastReply()["listen_seconds"]!=nil{t.Fatal("non-assistant renewed listening")}
 a.command(command{5,"close_camera",nil,"assistant"})
 a.command(command{6,"continue_camera",nil,"assistant"})
 if d.lastReply()["ok"]!=false||d.count("camera.open")!=1{t.Fatal("continue reopened a closed session")}
}
func TestRealtimeBudgetAndFollowup(t *testing.T){
 a,d,_:=configuredApp(t);a.cfg.AnalysisTimeout=100*time.Millisecond
 a.vision=func(ctx context.Context,_ visionConfig,_ string,_ ...[]byte)(string,error){<-ctx.Done();return "",ctx.Err()}
 a.command(command{1,"inspect",object{"question":"Was ist das?"},"assistant"});answer(t,a)
 if d.lastReply()["ok"]!=false||d.lastReply()["listen_seconds"]!=90||!strings.Contains(d.lastReply()["text"].(string),"dauerte zu lange")||a.active==nil{t.Fatal("timeout lost follow-up or returned wrong error")}
 if settings(nil,"de").AnalysisTimeout!=8*time.Second||settings(object{"analysis_timeout_seconds":float64(25)},"de").AnalysisTimeout!=25*time.Second||settings(object{"analysis_timeout_seconds":float64(60)},"de").AnalysisTimeout!=8*time.Second{t.Fatal("invalid timeout bounds")}
}
func TestVisionQuotaFailureNoRetry(t *testing.T){
 var calls atomic.Int32
 s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){calls.Add(1);w.WriteHeader(429);fmt.Fprint(w,"private response body")}));defer s.Close()
 v:=visionConfig{"gemini",s.URL+"/models/{model}:generateContent","test","secret-key"}
 result,e:=v.analyze(context.Background(),"private question",tinyJPEG())
 if e==nil||!strings.Contains(e.Error(),"HTTP 429")||strings.Contains(e.Error(),"private")||result!=""||calls.Load()!=1{t.Fatal("quota error not handled safely")}
}
