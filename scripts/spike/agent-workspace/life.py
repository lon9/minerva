import subprocess,time,json,yaml,datetime as dt
NS='env-spike-sandbox'; B=['kubectl','-n',NS]
def k(*a,inp=None,check=True):
    r=subprocess.run(B+list(a),input=inp,capture_output=True,text=True)
    if check and r.returncode: raise SystemExit(f'{a}: {r.stderr}')
    return r.stdout
tmpl=list(yaml.safe_load_all(open('base.yaml')))[1]
spec=json.loads(json.dumps(tmpl['spec']['podTemplate']))
spec['spec']['containers'][0]['volumeMounts']=[{'name':'work','mountPath':'/work'}]
sb={'apiVersion':'agents.x-k8s.io/v1beta1','kind':'Sandbox','metadata':{'name':'pv','namespace':NS},
    'spec':{'podTemplate':spec,'volumeClaimTemplates':[{'metadata':{'name':'work'},'spec':{'accessModes':['ReadWriteOnce'],'resources':{'requests':{'storage':'1Gi'}}}}]}}
t=time.monotonic(); k('apply','-f','-',inp=json.dumps(sb)); k('wait','--for=condition=Ready','sandbox/pv','--timeout=180s'); print('create with PVC %.2fs'%(time.monotonic()-t))
k('exec','pv','--','sh','-c','echo kept > /work/a; echo lost > /tmp/b')
t=time.monotonic(); k('patch','sandbox','pv','--type=merge','-p','{"spec":{"operatingMode":"Suspended"}}'); k('wait','--for=delete','pod/pv','--timeout=120s'); print('suspend (pod gone) %.2fs'%(time.monotonic()-t))
print('pvc after suspend:',k('get','pvc','-o','name').strip())
t=time.monotonic(); k('patch','sandbox','pv','--type=merge','-p','{"spec":{"operatingMode":"Running"}}')
while subprocess.run(B+['exec','pv','--','true'],capture_output=True).returncode: time.sleep(0.2)
print('resume (exec works) %.2fs'%(time.monotonic()-t))
print('files:',k('exec','pv','--','sh','-c','cat /work/a; ls /tmp/b 2>&1 || true').split())
at=(dt.datetime.now(dt.timezone.utc)+dt.timedelta(seconds=20)).strftime('%Y-%m-%dT%H:%M:%SZ')
t=time.monotonic(); k('patch','sandbox','pv','--type=merge','-p',json.dumps({'spec':{'shutdownTime':at,'shutdownPolicy':'Delete'}}))
k('wait','--for=delete','sandbox/pv','--timeout=120s'); print('shutdownTime +20s: sandbox gone after %.1fs'%(time.monotonic()-t))
time.sleep(10); print('left:',k('get','pod,pvc,svc','-o','name').split())
