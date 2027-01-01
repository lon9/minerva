import socket,ssl,urllib.request,json
def get(url):
    try:
        with urllib.request.urlopen(url,timeout=6) as r: return 'OK %s'%r.status
    except Exception as e: return 'NG '+type(e).__name__+' '+str(e)[:70]
def tcp(ip,port):
    try: socket.create_connection((ip,port),timeout=4).close(); return 'OK'
    except Exception as e: return 'NG '+type(e).__name__
def resolve(n):
    try: return socket.gethostbyname(n)
    except Exception as e: return 'NG '+type(e).__name__
def sni(ip,host,path='/'):
    try:
        c=ssl.create_default_context()
        with c.wrap_socket(socket.create_connection((ip,443),timeout=6),server_hostname=host) as s:
            s.sendall(f'GET {path} HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n'.encode()); return s.recv(64).split(b'\r\n')[0].decode()
    except Exception as e: return 'NG '+type(e).__name__+' '+str(e)[:60]
print('allowed  https://pypi.org/simple/pip/ :',get('https://pypi.org/simple/pip/'))
print('denied   https://example.com/        :',get('https://example.com/'))
print('denied   1.1.1.1:443 by IP           :',tcp('1.1.1.1',443))
print('denied   metadata 169.254.169.254:80 :',tcp('169.254.169.254',80))
print('denied   kube API 10.96.0.1:443      :',tcp('10.96.0.1',443))
print('dns      unlisted name               :',resolve('leak-test.example.org'))
ip=resolve('pypi.org')
for h in ['www.python.org','www.fastly.com','pypi.python.org']:
    print(f'same-IP  SNI={h} on pypi.org IP :',sni(ip,h))
def front(ip,sni_name,host):
    try:
        c=ssl.create_default_context()
        with c.wrap_socket(socket.create_connection((ip,443),timeout=6),server_hostname=sni_name) as s:
            s.sendall(f'GET / HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n'.encode()); return s.recv(64).split(b'\r\n')[0].decode()
    except Exception as e: return 'NG '+type(e).__name__+' '+str(e)[:60]
print('fronting SNI=pypi.org Host=www.python.org :',front(ip,'pypi.org','www.python.org'))
