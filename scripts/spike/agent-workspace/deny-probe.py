import socket
def tcp(h,p):
    try: socket.create_connection((h,p),timeout=4).close(); return 'open'
    except Exception as e: return 'blocked ('+type(e).__name__+')'
def dns(n):
    try: socket.gethostbyname(n); return 'resolves'
    except Exception as e: return 'blocked ('+type(e).__name__+')'
print('internet 1.1.1.1:443', tcp('1.1.1.1',443), '| kube API', tcp('10.96.0.1',443), '| DNS', dns('pypi.org'))
