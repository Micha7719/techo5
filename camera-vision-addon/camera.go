package main

import (
 "context"
 "errors"
 "net"
 "net/http"
 "net/url"
 "time"
)

type camera struct { ID string `json:"id"`; Name string `json:"name"` }
type cameraList struct { Cameras []camera `json:"cameras"` }
type cameraState struct { Open bool `json:"open"`; Camera string `json:"camera"`; Why string `json:"why"` }
type cameraStill struct { Camera string `json:"camera"`; Width int `json:"width"`; Height int `json:"height"`; JPEG []byte `json:"jpeg"` }
const maxStill=256*1024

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
// unencrypted local vision endpoints. Explicit HTTPS model
// endpoints can be public.
func httpClient(local,loop bool,timeout time.Duration) *http.Client {
 t:=&http.Transport{DisableKeepAlives:true,ResponseHeaderTimeout:timeout,
 DialContext:func(ctx context.Context,network,addr string)(net.Conn,error){
   h,p,e:=net.SplitHostPort(addr);if e!=nil{return nil,e}
   if !local{return (&net.Dialer{Timeout:5*time.Second}).DialContext(ctx,network,addr)}
   ips,e:=net.DefaultResolver.LookupIPAddr(ctx,h);if e!=nil{return nil,e}
   for _,ip:=range ips {if privateIP(ip.IP,loop){c,e:=(&net.Dialer{Timeout:3*time.Second}).DialContext(ctx,network,net.JoinHostPort(ip.IP.String(),p));if e==nil{return c,nil}}}
   return nil,errors.New("local endpoint is not reachable on the LAN")
 },TLSHandshakeTimeout:5*time.Second}
 return &http.Client{Transport:t,Timeout:timeout,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
}
