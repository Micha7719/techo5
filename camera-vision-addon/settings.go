package main

import (
 "errors"
 "strings"
)
type config struct { Cameras []camera; Vision visionConfig; English bool }
func get(m map[string]any,k string)string{s,_:=m[k].(string);return strings.TrimSpace(s)}
func secret(m map[string]any,k string)string{s,_:=m[k].(string);return s}
func settings(m map[string]any,lang string)(config,error){
 c:=config{English:!strings.HasPrefix(strings.ToLower(lang),"de")}
 internalName:="Interne Kamera";if c.English{internalName="Internal camera"}
 uri:=get(m,"internal_url");if uri==""{uri="http://127.0.0.1:8181/camera.jpg"}
 user:=get(m,"internal_user");if user==""{user="camera"}
 if _,e:=validURL(uri);e!=nil{return c,errors.New("Ungültige Adresse der internen Kamera.")}
 c.Cameras=append(c.Cameras,camera{internalName,uri,user,secret(m,"internal_password"),true})
 for _,p:=range []string{"external1_","external2_"}{
  n,u:=get(m,p+"name"),get(m,p+"url")
  if n==""&&u==""{continue};if n==""||u==""{return c,errors.New("Externe Kamera benötigt Name und Adresse.")}
  if _,e:=validURL(u);e!=nil{return c,errors.New("Externe Kamera benötigt eine HTTP(S)-JPEG- oder MJPEG-Adresse.")}
  n=safeText(n,80)
  if n==""{return c,errors.New("Ungültiger Kameraname.")}
  for _,old:=range c.Cameras{if strings.EqualFold(old.Name,n){return c,errors.New("Kameranamen müssen unterschiedlich sein.")}}
  c.Cameras=append(c.Cameras,camera{n,u,get(m,p+"user"),secret(m,p+"password"),false})
 }
 c.Vision=visionConfig{get(m,"vision_provider"),get(m,"vision_endpoint"),get(m,"vision_model"),secret(m,"vision_key")}
 if c.Vision.Provider==""{c.Vision.Provider="openai"}
 return c,nil
}
func (c config) find(name string)(camera,bool){
 name=strings.TrimSpace(name)
 if name==""||strings.EqualFold(name,"internal")||strings.EqualFold(name,"intern")||strings.EqualFold(name,"built-in"){if len(c.Cameras)>0{return c.Cameras[0],true}}
 for _,cam:=range c.Cameras{if strings.EqualFold(cam.Name,name){return cam,true}}
 return camera{},false
}
