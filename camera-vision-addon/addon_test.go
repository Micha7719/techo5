package main

import (
 "bytes"
 "context"
 "crypto/md5"
 "encoding/binary"
 "encoding/hex"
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
 "sync/atomic"
 "testing"
 "time"
)

func tinyJPEG()[]byte{im:=image.NewRGBA(image.Rect(0,0,20,20));im.Set(2,2,color.RGBA{255,0,0,255});var b bytes.Buffer;_ = jpeg.Encode(&b,im,nil);return b.Bytes()}
func TestDigestCamera(t *testing.T){
 raw:=tinyJPEG()
 var received atomic.Int32
 server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  auth:=r.Header.Get("Authorization")
  if auth==""{w.Header().Set("WWW-Authenticate",`Digest realm="Camera", nonce="abc", qop="auth", algorithm=MD5`);w.WriteHeader(401);return}
  received.Add(1)
  if !strings.HasPrefix(auth,"Digest "){t.Error("not digest");w.WriteHeader(403);return}
  fields:=map[string]string{};for _,p:=range digestFields.FindAllStringSubmatch(auth[7:],-1){v:=p[2];if v==""{v=p[3]};fields[p[1]]=v}
  h:=func(s string)string{b:=md5.Sum([]byte(s));return hex.EncodeToString(b[:])}
  expected:=h(h("camera:Camera:testpass")+":abc:00000001:"+fields["cnonce"]+":auth:"+h("GET:"+r.URL.RequestURI()))
  if fields["response"]!=expected{t.Error("invalid digest");w.WriteHeader(403);return}
  w.Header().Set("Content-Type","image/jpeg");_,_=w.Write(raw)
 }))
 defer server.Close()
 im,e:=fetchCamera(context.Background(),camera{"Internal",server.URL+"/camera.jpg","camera","testpass",true});if e!=nil||im.Bounds().Dx()!=20||received.Load()!=1{t.Fatalf("digest camera failed: %v",e)}
}
func TestMJPEGAndRedirect(t *testing.T){
 raw:=tinyJPEG();server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.URL.Path=="/redirect"{http.Redirect(w,r,"/camera",302);return}
  w.Header().Set("Content-Type","multipart/x-mixed-replace; boundary=frame")
  fmt.Fprint(w,"--frame\r\nContent-Type: image/jpeg\r\n\r\n");_,_=w.Write(raw);fmt.Fprint(w,"\r\n--frame--\r\n")
 }));defer server.Close()
 if _,e:=fetchCamera(context.Background(),camera{URL:server.URL+"/camera",Internal:true});e!=nil{t.Fatal(e)}
 if _,e:=fetchCamera(context.Background(),camera{URL:server.URL+"/redirect",Internal:true});e==nil{t.Fatal("redirect followed")}
 if _,e:=fetchCamera(context.Background(),camera{URL:server.URL+"/camera"});e==nil{t.Fatal("external camera accepted loopback")}
}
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
type dummy struct{records []record}
func (d *dummy)call(_ context.Context,op string,args any,_ any)error{d.records=append(d.records,record{op,args});return nil}
func (d *dummy)count(op string)int{n:=0;for _,r:=range d.records{if r.op==op{n++}};return n}
func (d *dummy)lastReply()object{for i:=len(d.records)-1;i>=0;i--{if d.records[i].op=="command.reply"{return d.records[i].args.(object)}};return nil}
func configuredApp(t *testing.T)(*app,*dummy,*atomic.Int32){
 ctx,cancel:=context.WithCancel(context.Background());t.Cleanup(cancel)
 d:=&dummy{};a:=newApp(ctx,d,"de")
 a.cfg=config{Cameras:[]camera{{"Interne Kamera","http://127.0.0.1:8181/camera.jpg","camera","pass",true},{"Drucker","http://192.168.1.2/image","","",false}},Vision:visionConfig{"openai","https://example.com/v1/chat/completions","test",""}}
 a.configOK=true;a.muteKnown=true
 a.fetch=func(_ context.Context,_ camera)(imageFrame,error){return func(_,_,_ int)([]byte,error){return tinyJPEG(),nil},nil}
 var calls atomic.Int32
 a.vision=func(_ context.Context,_ visionConfig,q string,im ...[]byte)(string,error){calls.Add(int32(len(im)));return "Bildbeobachtung: "+q,nil}
 return a,d,&calls
}
func ev(name string,v any)message{b,_:=json.Marshal(v);return message{Event:name,Data:b}}
func answer(t *testing.T,a *app){t.Helper();select{case r:=<-a.answers:a.onAnswer(r);case <-time.After(2*time.Second):t.Fatal("analysis not completed")}}
func TestCameraLifecycle(t *testing.T){
 a,d,calls:=configuredApp(t)
 a.command(command{1,"open_camera",nil,"assistant"})
 if a.active==nil||d.count("screen.open")!=1||calls.Load()!=0{t.Fatal("preview not opened or image sent")}
 a.event(ev("screen.state",object{"on":"page","shown":true}))
 select{case r:=<-a.frames:a.showFrame(r);case <-time.After(time.Second):t.Fatal("no preview")}
 if calls.Load()!=0||d.count("image.put")!=1{t.Fatal("preview incorrectly analyzed")}
 a.command(command{2,"inspect",object{"question":"Was ist das?"},"action"})
 if calls.Load()!=0||d.lastReply()["ok"]!=false{t.Fatal("non-assistant image request accepted")}
 a.command(command{3,"inspect",object{"question":"Was ist das?"},"assistant"});answer(t,a)
 if calls.Load()!=1||len(a.previous)==0||d.lastReply()["ok"]!=true{t.Fatal("inspection failed")}
 a.command(command{4,"switch_camera",object{"camera":"Drucker"},"assistant"})
 if a.active.camera.Name!="Drucker"||calls.Load()!=1||len(a.previous)==0{t.Fatal("switch failed or forgot comparison")}
 a.command(command{5,"compare",object{"question":"Vergleiche"},"assistant"});answer(t,a)
 if calls.Load()!=3{t.Fatal("comparison must send exactly two images")}
 a.event(ev("device.state",object{"muted":true}))
 if a.active!=nil||a.previous!=nil||d.count("screen.close")==0{t.Fatal("mute did not close and forget")}
 a.command(command{6,"open_camera",nil,"assistant"})
 if a.active!=nil||d.lastReply()["ok"]!=false{t.Fatal("opened while muted")}
}
func TestCloseCancelsAnalysis(t *testing.T){
 a,d,_:=configuredApp(t);a.command(command{1,"open_camera",nil,"assistant"})
 started:=make(chan struct{});canceled:=make(chan struct{})
 a.vision=func(ctx context.Context,_ visionConfig,_ string,_ ...[]byte)(string,error){close(started);<-ctx.Done();close(canceled);return "late",ctx.Err()}
 a.command(command{2,"inspect",object{"question":"look"},"assistant"})
 select{case <-started:case <-time.After(time.Second):t.Fatal("not started")}
 a.event(ev("screen.state",object{"on":"page","shown":false}))
 select{case <-canceled:case <-time.After(time.Second):t.Fatal("not canceled")}
 if a.active!=nil||a.previous!=nil||d.lastReply()["ok"]!=false{t.Fatal("screen close did not cancel")}
 a.onAnswer(analysisResult{id:1,text:"late",command:command{Call:2}})
 if d.lastReply()["ok"]!=false{t.Fatal("late result resurrected canceled conversation")}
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
