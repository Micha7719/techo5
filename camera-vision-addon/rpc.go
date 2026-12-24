package main

import (
 "context"
 "encoding/binary"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net"
 "sync"
 "time"
)

// A single connection receives commands and events. Responses are demultiplexed
// separately, so a command handler can call the daemon without blocking events.
type daemonError struct { Op, Code string }
func (e *daemonError) Error() string { return fmt.Sprintf("daemon %s: %s",e.Op,e.Code) }
func hasCode(err error,code string)bool{var e *daemonError;return errors.As(err,&e)&&e.Code==code}

type message struct {
 ID uint64 `json:"id"`
 OK bool `json:"ok"`
 Result json.RawMessage `json:"result"`
 Error struct { Code string `json:"code"`; Message string `json:"message"` } `json:"error"`
 Event string `json:"event"`
 Data json.RawMessage `json:"data"`
}
type daemon struct {
 conn net.Conn
 mu sync.Mutex
 write sync.Mutex
 next uint64
 pending map[uint64]chan message
 events chan message
 done chan struct{}
 once sync.Once
}
func connect(ctx context.Context, path string) (*daemon,error) {
 c,e:=(&net.Dialer{}).DialContext(ctx,"unix",path);if e!=nil{return nil,e}
 d:=&daemon{conn:c,pending:map[uint64]chan message{},events:make(chan message,128),done:make(chan struct{})}
 go d.read();return d,nil
}
func (d *daemon) close(){d.once.Do(func(){close(d.done);d.conn.Close()})}
func (d *daemon) read(){
 defer d.close()
 for {var h [4]byte;if _,e:=io.ReadFull(d.conn,h[:]);e!=nil{return};n:=binary.BigEndian.Uint32(h[:]);if n==0||n>353624{return};b:=make([]byte,n);if _,e:=io.ReadFull(d.conn,b);e!=nil{return};var m message;if json.Unmarshal(b,&m)!=nil{return}
 if m.Event!="" {select {case d.events<-m:case <-d.done:return;default:return};continue}
 d.mu.Lock();c:=d.pending[m.ID];d.mu.Unlock();if c!=nil {select {case c<-m:default:}}
 }
}
func (d *daemon) call(ctx context.Context,op string,args any,out any) error {
 d.mu.Lock();d.next++;id:=d.next;c:=make(chan message,1);d.pending[id]=c;d.mu.Unlock()
 defer func(){d.mu.Lock();delete(d.pending,id);d.mu.Unlock()}()
 b,e:=json.Marshal(map[string]any{"id":id,"op":op,"args":args});if e!=nil{return e};if len(b)>353624{return errors.New("request too large")}
 frame:=make([]byte,4+len(b));binary.BigEndian.PutUint32(frame,uint32(len(b)));copy(frame[4:],b)
 d.write.Lock();d.conn.SetWriteDeadline(time.Now().Add(2*time.Second));_,e=d.conn.Write(frame);d.write.Unlock();if e!=nil{d.close();return e}
 select {case <-ctx.Done():return ctx.Err();case <-d.done:return io.EOF;case m:=<-c:if !m.OK{return &daemonError{op,m.Error.Code}};if out!=nil{return json.Unmarshal(m.Result,out)};return nil}
}
