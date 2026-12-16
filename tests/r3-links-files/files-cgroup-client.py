# Upload one fictional file to a chooser request; print ACCEPTED <status> or REFUSED <error>.
# key "-" first lists pending requests (GET /requests), as any accepted peer can.
import http.client, json, socket, sys
sock, key, name = sys.argv[1], sys.argv[2], sys.argv[3]
class C(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM); self.sock.settimeout(3); self.sock.connect(sock)
try:
    if key == '-':
        c = C('localhost'); c.request('GET', '/requests'); r = c.getresponse(); data = json.loads(r.read())
        key = data['uploads'][0]['id']; print('LISTED', len(data['uploads']))
    c = C('localhost'); body = b'FICTIONAL'
    c.request('POST', '/upload?id=' + key + '&name=' + name, body, {'Content-Length': str(len(body))})
    r = c.getresponse(); r.read(); print('ACCEPTED', r.status)
except Exception as e:
    print('REFUSED', type(e).__name__)
