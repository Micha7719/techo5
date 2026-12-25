package main

import (
 "strings"
 "time"
)

type config struct { Vision visionConfig; English bool; Listen int; AnalysisTimeout time.Duration }
func get(m map[string]any,k string)string{s,_:=m[k].(string);return strings.TrimSpace(s)}
func secret(m map[string]any,k string)string{s,_:=m[k].(string);return s}
func settings(m map[string]any,lang string)config{
 c:=config{English:!strings.HasPrefix(strings.ToLower(lang),"de"),Listen:90,AnalysisTimeout:8*time.Second}
 c.Vision=visionConfig{get(m,"vision_provider"),get(m,"vision_endpoint"),get(m,"vision_model"),secret(m,"vision_key")}
 if c.Vision.Provider==""{c.Vision.Provider="openai"}
 if n,ok:=m["listen_seconds"].(float64);ok&&n>=20&&n<=90{c.Listen=int(n)}
 if n,ok:=m["analysis_timeout_seconds"].(float64);ok&&n>=5&&n<=25{c.AnalysisTimeout=time.Duration(n)*time.Second}
 return c
}
