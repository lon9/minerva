import subprocess,time,json,yaml,statistics,hashlib,os,signal,concurrent.futures as cf
NS='env-spike-sandbox'; B=['kubectl','-n',NS]
def run(*a,**kw): return subprocess.run(B+list(a),capture_output=True,**kw)
tmpl=list(yaml.safe_load_all(open('base.yaml')))[1]
sb={'apiVersion':'agents.x-k8s.io/v1beta1','kind':'Sandbox','metadata':{'name':'box','namespace':NS},'spec':{'podTemplate':tmpl['spec']['podTemplate']}}
run('apply','-f','-',input=json.dumps(sb).encode(),check=True); run('wait','--for=condition=Ready','sandbox/box','--timeout=120s',check=True)
def x(cmd,**kw): return run('exec','-i','box','--',*cmd,**kw)
print('uname',x(['uname','-r']).stdout.decode().strip(),'| dmesg',x(['sh','-c','dmesg 2>/dev/null | head -1']).stdout.decode().strip())
t=[]
for i in range(20):
    s=time.monotonic(); x(['true'],input=b'',check=True); t.append(time.monotonic()-s)
print('exec true median=%.3fs max=%.3fs'%(statistics.median(t),max(t)))
r=x(['sh','-c','echo out; echo err >&2; exit 7'],input=b''); print('exit',r.returncode,'stdout',r.stdout,'stderr',r.stderr)
r=x(['sh','-c','wc -c'],input=b'hello'); print('stdin wc',r.stdout.strip())
s=time.monotonic(); r=x(['sh','-c','head -c 50000000 /dev/zero'],input=b''); print('50MB stdout bytes',len(r.stdout),'%.2fs'%(time.monotonic()-s))
with cf.ThreadPoolExecutor(20) as p:
    s=time.monotonic(); rs=list(p.map(lambda i:x(['sh','-c','sleep 1; echo %d'%i],input=b'').returncode,range(20)))
    print('20 parallel exec: %.2fs failures=%d'%(time.monotonic()-s,sum(1 for c in rs if c)))
for mb in (1,10,100):
    data=os.urandom(mb*1000000); h=hashlib.sha256(data).hexdigest()
    s=time.monotonic(); u=x(['sh','-c',f'cat > /tmp/f{mb}'],input=data); up=time.monotonic()-s
    got=x(['sha256sum',f'/tmp/f{mb}'],input=b'').stdout.decode().split()[0]
    s=time.monotonic(); d=x(['cat',f'/tmp/f{mb}'],input=b''); down=time.monotonic()-s
    print(f'{mb}MB up {up:.2f}s ok={got==h and u.returncode==0} down {down:.2f}s ok={hashlib.sha256(d.stdout).hexdigest()==h}')
open('local.bin','wb').write(os.urandom(1000000))
r=run('cp','local.bin','box:/tmp/cp.bin'); r2=run('cp','box:/tmp/cp.bin','back.bin'); print('kubectl cp',r.returncode,r2.returncode,open('local.bin','rb').read()==open('back.bin','rb').read(),r2.stderr[:200])
# does killing the client stop the command inside?
def alive(tag): return x(['sh','-c',f'for p in /proc/[0-9]*; do tr "\\0" " " < $p/cmdline 2>/dev/null; echo; done | grep -c "^sleep {tag}"'],input=b'').stdout.strip()
p=subprocess.Popen(B+['exec','box','--','sleep','311'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL); time.sleep(2); print('before kill',alive(311)); p.send_signal(signal.SIGINT); p.wait(); time.sleep(3); print('after client SIGINT',alive(311))
r=x(['timeout','2','sleep','312'],input=b''); print('in-box timeout exit',r.returncode,'remaining',alive(312))
x(['sh','-c','cd /tmp && nohup python3 -m http.server 8000 >/dev/null 2>&1 &'],input=b'',check=True); time.sleep(1)
pf=subprocess.Popen(B+['port-forward','pod/box','18999:8000'],stdout=subprocess.PIPE,stderr=subprocess.PIPE); time.sleep(3)
c=subprocess.run(['curl','-s','-o','/dev/null','-w','%{http_code}','--max-time','5','http://127.0.0.1:18999/'],capture_output=True); time.sleep(1); pf.terminate(); o,e=pf.communicate()
print('port-forward curl',c.returncode,c.stdout.decode(),'|',e.decode().strip()[-250:])
