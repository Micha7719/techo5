"""Exercise the actual TECHO5 fake daemon with local synthetic camera and model."""
import base64, json, pathlib, queue, subprocess, sys, tempfile, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
base=pathlib.Path(__file__).resolve().parent
jpeg=base64.b64decode((base/"test-jpeg.b64").read_text())
class Handler(BaseHTTPRequestHandler):
    def log_message(self,*a): pass
    def do_GET(self):
        if self.path!="/camera.jpg": self.send_error(404); return
        self.send_response(200); self.send_header("Content-Type","image/jpeg"); self.send_header("Content-Length",str(len(jpeg))); self.end_headers(); self.wfile.write(jpeg)
    def do_POST(self):
        if self.path!="/v1/chat/completions": self.send_error(404); return
        body=json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        parts=body["messages"][1]["content"]
        assert sum(p["type"]=="image_url" for p in parts)==1
        self.server.analysis_count+=1
        data=json.dumps({"choices":[{"message":{"content":"Mock analysis OK"}}]}).encode()
        self.send_response(200); self.send_header("Content-Type","application/json"); self.send_header("Content-Length",str(len(data))); self.end_headers(); self.wfile.write(data)
server=ThreadingHTTPServer(("127.0.0.1",0),Handler)
server.analysis_count=0
threading.Thread(target=server.serve_forever,daemon=True).start()
url=f"http://127.0.0.1:{server.server_port}"
with tempfile.TemporaryDirectory() as tmp:
    settings=pathlib.Path(tmp)/"settings.json"
    settings.write_text(json.dumps({"internal_url":url+"/camera.jpg","internal_password":"mock-password","vision_provider":"openai","vision_endpoint":url+"/v1/chat/completions","vision_model":"mock"}))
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
            if fragment in l:return
        raise RuntimeError("Did not see: "+fragment)
    try:
        # The daemon and client first exchange hello and set the page.
        time.sleep(2)
        send("assistant list_cameras")
        wait("the assistant is answered:")
        send("assistant open_camera")
        wait("the assistant is answered:")
        assert server.analysis_count==0, "Opening preview must not analyze"
        send('assistant inspect {"question":"What is in this synthetic picture?"}')
        wait("Mock analysis OK")
        assert server.analysis_count==1, "Exactly one explicit model request expected"
        send("assistant close_camera")
        wait("the assistant is answered:")
        send("quit")
        p.wait(timeout=10)
        if p.returncode!=0: raise RuntimeError(f"fake exited {p.returncode}")
    finally:
        if p.poll() is None: p.terminate();p.wait(timeout=5)
        server.shutdown()
