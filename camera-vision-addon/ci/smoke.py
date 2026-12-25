"""Exercise native camera1/listen1 against the actual upstream fake daemon."""
import base64, json, pathlib, queue, subprocess, sys, tempfile, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
base=pathlib.Path(__file__).resolve().parent
class Handler(BaseHTTPRequestHandler):
    def log_message(self,*a): pass
    def do_POST(self):
        if self.path!="/v1/chat/completions": self.send_error(404); return
        body=json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        parts=body["messages"][1]["content"]
        images=[base64.b64decode(p["image_url"]["url"].split(",",1)[1],validate=True) for p in parts if p["type"]=="image_url"]
        assert len(images) in (1,2) and all(0<len(i)<=256*1024 and i[:2]==b"\xff\xd8" for i in images)
        self.server.captures.append(images)
        data=json.dumps({"choices":[{"message":{"content":"Mock analysis OK"}}]}).encode()
        self.send_response(200); self.send_header("Content-Type","application/json"); self.send_header("Content-Length",str(len(data))); self.end_headers(); self.wfile.write(data)
server=ThreadingHTTPServer(("127.0.0.1",0),Handler)
server.captures=[]
threading.Thread(target=server.serve_forever,daemon=True).start()
url=f"http://127.0.0.1:{server.server_port}"
with tempfile.TemporaryDirectory() as tmp:
    settings=pathlib.Path(tmp)/"settings.json"
    settings.write_text(json.dumps({"vision_provider":"openai","vision_endpoint":url+"/v1/chat/completions","vision_model":"mock","listen_seconds":60}))
    p=subprocess.Popen([sys.argv[1],"-manifest",str(base.parent/"addon.json"),"-settings",str(settings),"--",sys.argv[2]],stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,bufsize=1)
    lines=queue.Queue()
    def read():
        for l in p.stdout:
            print(l,end="",flush=True); lines.put(l)
    threading.Thread(target=read,daemon=True).start()
    def send(s):
        p.stdin.write(s+"\n");p.stdin.flush()
    def wait(fragment,timeout=20):
        end=time.monotonic()+timeout
        while time.monotonic()<end:
            try: l=lines.get(timeout=max(.01,end-time.monotonic()))
            except queue.Empty: break
            if fragment in l:return l
        raise RuntimeError("Did not see: "+fragment)
    try:
        time.sleep(2)
        send("assistant list_cameras")
        assert "This device" in wait("the assistant is answered:")
        send("assistant open_camera")
        wait("shows the camera This device")
        wait("the assistant is answered:")
        wait("would then listen for 60 seconds")
        assert not server.captures, "Opening preview must not analyze"
        send("assistant continue_camera")
        wait("the assistant is answered:")
        wait("would then listen for 60 seconds")
        assert not server.captures, "Continuing preview must not analyze"
        send("voice listening")
        send("voice thinking")
        time.sleep(.2)
        send('assistant inspect {"question":"What is in this synthetic picture?"}')
        wait("Mock analysis OK")
        wait("would then listen for 60 seconds")
        assert [len(x) for x in server.captures]==[1]
        send('assistant inspect {"question":"What is in this synthetic picture?"}')
        wait("Mock analysis OK")
        wait("would then listen for 60 seconds")
        assert len(server.captures)==1, "A duplicate tool call must reuse the answer"
        send("voice replying")
        send("voice idle")
        send("voice listening")
        send("voice thinking")
        time.sleep(.2)
        send('assistant inspect {"question":"What is in this synthetic picture?"}')
        wait("Mock analysis OK")
        wait("would then listen for 60 seconds")
        assert len(server.captures)==2, "Same question in a new turn must capture again"
        send('assistant switch_camera {"camera":"Garden"}')
        wait("shows the camera Garden")
        wait("the assistant is answered:")
        wait("would then listen for 60 seconds")
        assert len(server.captures)==2
        send('assistant compare {"question":"Compare the synthetic views"}')
        wait("Mock analysis OK")
        wait("would then listen for 60 seconds")
        assert [len(x) for x in server.captures]==[1,1,2]
        assert server.captures[2][0]==server.captures[1][0] and server.captures[2][0]!=server.captures[2][1]
        send("camera close")
        wait("the camera view is closed: closed")
        send('assistant compare {"question":"Compare again"}')
        line=wait("assistant compare:")
        assert "previous" in line or "vorheriges" in line, line
        assert len(server.captures)==3
        send('assistant open_camera {"camera":"Front door"}')
        wait("shows the camera Front door")
        wait("the assistant is answered:")
        wait("would then listen for 60 seconds")
        send("assistant close_camera")
        wait("the camera view is closed: addon")
        wait("the assistant is answered:")
        send("quit")
        p.wait(timeout=10)
        if p.returncode!=0: raise RuntimeError(f"fake exited {p.returncode}")
    finally:
        if p.poll() is None: p.terminate();p.wait(timeout=5)
        server.shutdown()
