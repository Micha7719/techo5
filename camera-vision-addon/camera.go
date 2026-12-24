package main

import (
 "bytes"
 "context"
 "crypto/md5" // The device's documented HTTP Digest camera login uses MD5.
 "crypto/rand"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "fmt"
 "image"
 "image/jpeg"
 _ "image/png"
 "io"
 "mime"
 "mime/multipart"
 "net"
 "net/http"
 "net/url"
 "regexp"
 "strings"
 "time"
)

type camera struct { Name, URL, User, Password string; Internal bool }
const maxImage = 4 << 20
var errAuth = errors.New("Kamera-Anmeldung fehlgeschlagen. Zugangsdaten prüfen.")
var errFetch = errors.New("Kamerabild nicht erreichbar oder ungültig.")
func validURL(raw string) (*url.URL,error) {
 u,e:=url.Parse(raw)
 if e!=nil||u.Hostname()==""||u.User!=nil||u.Fragment!=""||(u.Scheme!="http"&&u.Scheme!="https") {return nil,errors.New("ungültige HTTP(S)-Adresse")}
 return u,nil
}
func privateIP(ip net.IP,loop bool) bool {
 if ip.IsLoopback(){return loop}
 if ip.IsUnspecified()||ip.IsMulticast()||ip.IsLinkLocalUnicast(){return false}
 if ip.IsPrivate(){return true}
 v:=ip.To4();return v!=nil&&v[0]==100&&v[1]>=64&&v[1]<=127
}
// No redirects, environmental proxies, or DNS rebinding to a non-LAN host for
// camera access or unencrypted local vision endpoints. Explicit HTTPS model
// endpoints can be public.
func httpClient(local,loop bool,timeout time.Duration) *http.Client {
 t:=&http.Transport{DisableKeepAlives:true,ResponseHeaderTimeout:timeout,
 DialContext:func(ctx context.Context,network,addr string)(net.Conn,error){
   h,p,e:=net.SplitHostPort(addr);if e!=nil{return nil,e}
   if !local{return (&net.Dialer{Timeout:5*time.Second}).DialContext(ctx,network,addr)}
   ips,e:=net.DefaultResolver.LookupIPAddr(ctx,h);if e!=nil{return nil,e}
   for _,ip:=range ips {if privateIP(ip.IP,loop){c,e:=(&net.Dialer{Timeout:3*time.Second}).DialContext(ctx,network,net.JoinHostPort(ip.IP.String(),p));if e==nil{return c,nil}}}
   return nil,errors.New("camera or local endpoint is not reachable on the LAN")
 },TLSHandshakeTimeout:5*time.Second}
 return &http.Client{Transport:t,Timeout:timeout,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
}
var digestFields = regexp.MustCompile(`([A-Za-z0-9_-]+)\s*=\s*(?:"((?:[^"\\]|\\.)*)"|([^,\s]+))`)
func digestHeader(challenge,user,password,method,uri string)(string,error){
 if !strings.HasPrefix(strings.ToLower(challenge),"digest "){return "",errAuth}
 m:=map[string]string{};for _,p:=range digestFields.FindAllStringSubmatch(challenge[7:],-1){v:=p[2];if v==""{v=p[3]};m[strings.ToLower(p[1])]=strings.NewReplacer(`\"`,`"`,`\\`,`\`).Replace(v)}
 realm,nonce:=m["realm"],m["nonce"];if realm==""||nonce==""{return "",errAuth}
 alg:=strings.ToUpper(m["algorithm"]);if alg==""{alg="MD5"}
 if alg!="MD5"&&alg!="MD5-SESS"&&alg!="SHA-256"&&alg!="SHA-256-SESS"{return "",errAuth}
 hash:=func(s string)string{if strings.HasPrefix(alg,"SHA-256"){h:=sha256.Sum256([]byte(s));return hex.EncodeToString(h[:])};h:=md5.Sum([]byte(s));return hex.EncodeToString(h[:])}
 var r [16]byte;if _,e:=rand.Read(r[:]);e!=nil{return "",errAuth};cnonce:=hex.EncodeToString(r[:])
 ha1:=hash(user+":"+realm+":"+password);if strings.HasSuffix(alg,"-SESS"){ha1=hash(ha1+":"+nonce+":"+cnonce)}
 ha2:=hash(method+":"+uri);response:=hash(ha1+":"+nonce+":"+ha2)
 qop:="";if m["qop"]!=""{for _,q:=range strings.Split(m["qop"],","){if strings.TrimSpace(q)=="auth"{qop="auth"}};if qop==""{return "",errAuth};response=hash(ha1+":"+nonce+":00000001:"+cnonce+":auth:"+ha2)}
 q:=func(s string)string{return `"`+strings.NewReplacer(`\`,`\\`,`"`,`\"`).Replace(s)+`"`}
 out:="Digest username="+q(user)+", realm="+q(realm)+", nonce="+q(nonce)+", uri="+q(uri)+", response="+q(response)+", algorithm="+alg
 if m["opaque"]!=""{out+=", opaque="+q(m["opaque"])}
 if qop!=""{out+=", qop=auth, nc=00000001, cnonce="+q(cnonce)}else if strings.HasSuffix(alg,"-SESS"){out+=", cnonce="+q(cnonce)}
 return out,nil
}
func fetchCamera(ctx context.Context,c camera)(image.Image,error){
 u,e:=validURL(c.URL);if e!=nil{return nil,errFetch}
 client:=httpClient(true,c.Internal,4*time.Second)
 do:=func(auth string,basic bool)(*http.Response,error){
  req,e:=http.NewRequestWithContext(ctx,"GET",u.String(),nil);if e!=nil{return nil,errFetch}
  req.Header.Set("Accept","image/jpeg, image/png, multipart/x-mixed-replace")
  req.Header.Set("Cache-Control","no-cache")
  if auth!=""{req.Header.Set("Authorization",auth)}else if basic{req.SetBasicAuth(c.User,c.Password)}
  return client.Do(req)
 }
 res,e:=do("",false);if e!=nil{return nil,errFetch}
 if res.StatusCode==401{
  challenges:=res.Header.Values("WWW-Authenticate");res.Body.Close()
  if c.User==""||c.Password==""{return nil,errAuth}
  var auth string;basic:=false
  for _,v:=range challenges{if strings.HasPrefix(strings.ToLower(v),"digest "){auth,e=digestHeader(v,c.User,c.Password,"GET",u.RequestURI());if e!=nil{return nil,errAuth};break};if strings.HasPrefix(strings.ToLower(v),"basic "){basic=true}}
  // Only encrypted external Basic credentials. The Show uses Digest.
  if auth==""&&!(basic&&u.Scheme=="https"&&!c.Internal){return nil,errAuth}
  res,e=do(auth,basic&&auth=="");if e!=nil{return nil,errFetch}
 }
 defer res.Body.Close()
 if res.StatusCode==401||res.StatusCode==403{return nil,errAuth}
 if res.StatusCode!=200{return nil,errFetch}
 var reader io.Reader=res.Body
 typ,params,_:=mime.ParseMediaType(res.Header.Get("Content-Type"))
 if strings.HasPrefix(typ,"multipart/"){
  if params["boundary"]==""{return nil,errFetch}
  p,e:=multipart.NewReader(io.LimitReader(res.Body,maxImage+8192),params["boundary"]).NextPart();if e!=nil{return nil,errFetch};reader=p
 }
 data,e:=io.ReadAll(io.LimitReader(reader,maxImage+1));if e!=nil||len(data)>maxImage{return nil,errFetch}
 return decodeBounded(data)
}
func decodeBounded(data []byte)(image.Image,error){
 cfg,_,e:=image.DecodeConfig(bytes.NewReader(data));if e!=nil||cfg.Width<1||cfg.Height<1||cfg.Width>4096||cfg.Height>4096||int64(cfg.Width)*int64(cfg.Height)>8_000_000{return nil,errFetch}
 im,_,e:=image.Decode(bytes.NewReader(data));if e!=nil{return nil,errFetch};return im,nil
}
// Resize and re-encode so even raw camera metadata never reaches the model.
func resize(im image.Image,maxW,maxH int) image.Image{
 b:=im.Bounds();w,h:=b.Dx(),b.Dy();if w<=maxW&&h<=maxH{return im}
 if w*maxH>h*maxW {h=max(1,h*maxW/w);w=maxW}else{w=max(1,w*maxH/h);h=maxH}
 dst:=image.NewRGBA(image.Rect(0,0,w,h));for y:=0;y<h;y++{for x:=0;x<w;x++{dst.Set(x,y,im.At(b.Min.X+x*b.Dx()/w,b.Min.Y+y*b.Dy()/h))}};return dst
}
func jpegBounded(im image.Image,maxW,maxH,limit int)([]byte,error){
 for attempt:=0;attempt<3;attempt++{scaled:=resize(im,maxW,maxH);for _,quality:=range []int{82,66,50,35}{var b bytes.Buffer;if e:=jpeg.Encode(&b,scaled,&jpeg.Options{Quality:quality});e!=nil{return nil,e};if b.Len()<=limit{return b.Bytes(),nil}};maxW=max(1,maxW*3/4);maxH=max(1,maxH*3/4)}
 return nil,fmt.Errorf("image too large")
}
