import json, threading, unittest
from http.server import BaseHTTPRequestHandler,HTTPServer
import saya_lab as s

class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        assert self.path=='/v1/chat/completions'
        req=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        assert req['model']=='auto'
        body=json.dumps({'choices':[{'message':{'content':'65'}}],'usage':{'prompt_tokens':12}}).encode()
        self.send_response(200)
        self.end_headers()
        self.wfile.write(body)

class TestHTTP(unittest.TestCase):
    def test_client(self):
        with HTTPServer(('127.0.0.1',0),Handler) as server:
            server.timeout=3
            worker=threading.Thread(target=server.handle_request)
            worker.start()
            p={'url':'http://127.0.0.1:%s'%server.server_port,'model':'auto'}
            result=s.evaluate(p,s.suite()[:1])[0]
            worker.join()
            self.assertTrue(result['passed'])
            self.assertEqual(result['prompt_tokens'],12)
