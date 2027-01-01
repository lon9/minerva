import subprocess,time,json,yaml,statistics
NS='env-spike-sandbox'
def k(*a,inp=None):
    return subprocess.run(['kubectl','-n',NS,*a],input=inp,capture_output=True,text=True,check=True).stdout
tmpl=list(yaml.safe_load_all(open('base.yaml')))[1]
def summary(n,x): print(n,'n=%d median=%.2fs min=%.2fs max=%.2fs'%(len(x),statistics.median(x),min(x),max(x)),flush=True)
cold=[]
for i in range(10):
    sb={'apiVersion':'agents.x-k8s.io/v1beta1','kind':'Sandbox','metadata':{'name':f'cold-{i}','namespace':NS},'spec':{'podTemplate':tmpl['spec']['podTemplate']}}
    t=time.monotonic(); k('apply','-f','-',inp=json.dumps(sb)); k('wait','--for=condition=Ready',f'sandbox/cold-{i}','--timeout=120s'); cold.append(time.monotonic()-t)
    k('delete','sandbox',f'cold-{i}','--wait=true'); k('wait','--for=delete',f'pod/cold-{i}','--timeout=120s')
summary('cold',cold)
pool={'apiVersion':'extensions.agents.x-k8s.io/v1beta1','kind':'SandboxWarmPool','metadata':{'name':'pool','namespace':NS},'spec':{'replicas':3,'sandboxTemplateRef':{'name':'ws'}}}
k('apply','-f','-',inp=json.dumps(pool))
def ready(): return json.loads(k('get','sandboxwarmpool','pool','-o','json')).get('status',{}).get('readyReplicas',0)
warm=[]
for i in range(10):
    while ready()<3: time.sleep(0.5)
    c={'apiVersion':'extensions.agents.x-k8s.io/v1beta1','kind':'SandboxClaim','metadata':{'name':f'c-{i}','namespace':NS},'spec':{'warmPoolRef':{'name':'pool'}}}
    t=time.monotonic(); k('apply','-f','-',inp=json.dumps(c)); k('wait','--for=condition=Ready',f'sandboxclaim/c-{i}','--timeout=120s'); warm.append(time.monotonic()-t)
    k('delete','sandboxclaim',f'c-{i}','--wait=true')
summary('warm',warm)
# baseline: the two kubectl calls alone
base=[]
for i in range(10):
    t=time.monotonic(); k('get','sandboxwarmpool','pool'); k('get','sandboxwarmpool','pool'); base.append(time.monotonic()-t)
summary('kubectl-overhead',base)
