import socket,ssl,re
ip=socket.gethostbyname('pypi.org')
def body(host):
    c=ssl.create_default_context()
    with c.wrap_socket(socket.create_connection((ip,443),timeout=8),server_hostname='pypi.org') as s:
        s.sendall(f'GET / HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n'.encode()); b=b''
        while True:
            d=s.recv(65536)
            if not d: break
            b+=d
    t=re.search(rb'<title>(.*?)</title>',b,re.S)
    return b.split(b'\r\n')[0], (t.group(1).strip()[:80] if t else None)
for h in ['pypi.org','www.python.org','docs.python.org']: print(h, body(h))
