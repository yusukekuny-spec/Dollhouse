"""Optional offline developer tools for Saya. Python 3.10+, standard library."""
import json, subprocess, time, statistics, threading, os, tempfile
from pathlib import Path

def telemetry(root=Path('/')):
    data = {}
    for kind in ('cpu','memory','io'):
        try:
            for line in (root/'proc/pressure'/kind).read_text().splitlines():
                mode,*fields=line.split()
                data[kind+'_'+mode]=float(dict(f.split('=') for f in fields)['avg10'])
        except (OSError,ValueError,KeyError): pass
    for card in (root/'sys/class/drm').glob('card[0-9]*'):
        if not card.name[4:].isdigit(): continue
        dev=card/'device'
        try:
            if (dev/'vendor').read_text().strip()!='0x1002': continue
        except OSError: continue
        for pattern,key,scale in [('gpu_busy_percent','busy_pct',1),('mem_info_vram_used','vram_bytes',1),
                ('hwmon/hwmon*/power1_average','watts',1e6),('hwmon/hwmon*/temp1_input','temp_c',1000)]:
            for f in dev.glob(pattern):
                try: data[card.name+'_'+key]=float(f.read_text())/scale
                except (ValueError,OSError): pass
    return data

def save(path,obj):
    path=Path(path)
    with tempfile.NamedTemporaryFile('w',dir=path.parent,delete=False) as f:
        json.dump(obj,f,allow_nan=False,indent=2)
    os.replace(f.name,path)

def benchmark(engine,binary,args,output,timeout=1800):
    if engine not in ('caldera','llama','hardware'): raise ValueError(engine)
    cmd=[binary]+(['--hardware'] if engine=='hardware' else ['-o','json'])+args
    samples=[]
    stop=threading.Event()
    def sample():
        while not stop.is_set():
            samples.append((time.monotonic(),telemetry()))
            stop.wait(.5)
    worker=threading.Thread(target=sample)
    start=time.monotonic()
    worker.start()
    try:
        run=subprocess.run(cmd,capture_output=True,text=True,timeout=timeout,check=True)
    finally:
        stop.set()
        worker.join()
    samples.append((time.monotonic(),telemetry()))
    raw=run.stdout if engine=='hardware' else json.loads(run.stdout)
    rows=raw if isinstance(raw,list) else [raw]
    speeds=[dict(prompt=r.get('n_prompt'),generated=r.get('n_gen'),tps=r['avg_ts'])
            for r in rows if isinstance(r,dict) and 'avg_ts' in r]
    energy={}
    for (a,x),(b,y) in zip(samples,samples[1:]):
        for k in x.keys() & y.keys():
            if k.endswith('_watts'):
                energy[k[:-6]]=energy.get(k[:-6],0)+(x[k]+y[k])*(b-a)/2
    report=dict(engine=engine,elapsed=time.monotonic()-start,raw=raw,speeds=speeds,
                gpu_joules_estimate=energy,samples=samples)
    save(output,report)
    return report

import urllib.request, math, random

def chat(profile,messages):
    url=profile['url'].rstrip('/')+'/v1/chat/completions'
    headers={'Content-Type':'application/json'}
    if profile.get('key_env'):
        headers['Authorization']='Bearer '+os.environ[profile['key_env']]
    body=dict(profile.get('options',{}),model=profile['model'],messages=messages,stream=False)
    req=urllib.request.Request(url,json.dumps(body).encode(),headers)
    start=time.monotonic()
    with urllib.request.urlopen(req,timeout=profile.get('timeout',120)) as res:
        response=json.load(res)
    return response['choices'][0]['message']['content'],time.monotonic()-start,response.get('usage',{})

def optimize(profiles,cases,ask=chat):
    """Alternate order, compare equal workloads, retain baseline in every round."""
    if len(profiles)<2 or not cases: raise ValueError('need baseline, candidate and tasks')
    active=list(profiles)
    history=[]
    for repeats in [1,3,5]:
        times={p:[] for p in active}
        for i in range(repeats):
            for p in active[::1 if i%2==0 else -1]:
                if p not in times: continue
                try:
                    elapsed=0
                    for case in cases:
                        answer,t,usage=ask(profiles[p],case['messages'])
                        if not valid(answer,case) or not math.isfinite(t) or t<=0:
                            raise ValueError('quality or timing failure')
                        elapsed+=t
                    times[p].append(elapsed)
                except (OSError,ValueError,KeyError,IndexError,TypeError) as exc:
                    if p==active[0]: raise RuntimeError('baseline failed') from exc
                    history.append(dict(rejected=p,error=type(exc).__name__))
                    del times[p]
        scores={p:statistics.median(v) for p,v in times.items()}
        history.append(dict(seconds=times,median=scores))
        base=active[0]
        others=sorted((p for p in times if p!=base),key=scores.get)
        active=[base]+others[:max(1,(len(others)+1)//2)]
    best=min(scores,key=scores.get)
    if scores[best]*1.03>scores[base]: best=base
    return dict(recommended=best,history=history)

def cache_probe(profile,prefix,questions,ask=chat):
    results=[]
    for q in questions:
        _,t,u=ask(profile,[dict(role='system',content=prefix),dict(role='user',content=q)])
        results.append(dict(seconds=t,cached=(u.get('prompt_tokens_details') or {}).get('cached_tokens')))
    return results

def valid(answer,case):
    if not isinstance(answer,str): return False
    if 'json' in case:
        def unique(pairs):
            if len(dict(pairs))!=len(pairs): raise ValueError('duplicate key')
            return dict(pairs)
        try:
            obj=json.loads(answer,object_pairs_hook=unique)
            return json.dumps(obj,sort_keys=True,allow_nan=False)==json.dumps(case['json'],sort_keys=True,allow_nan=False)
        except ValueError: return False
    return answer.strip()==case['exact']

def suite(depths=(230,600,2048),seed=17):
    rng=random.Random(seed)
    def task(prompt,**expected):
        return dict(messages=[dict(role='user',content=prompt)],**expected)
    cases=[task('Return only the result of 37 + 28.',exact='65'),
           task('Devuelve solo la segunda palabra de esta lista: sol, mar, luna.',exact='mar'),
           task('Return only JSON with key count as integer 2 and key ready as boolean true.',json={'count':2,'ready':True}),
           task('Python: what does len(set([3,3,4])) return? Reply only with the number.',exact='2')]
    for depth in depths:
        words=rng.choices('harbor vessel ocean wind rain sailor mast tide ship cloud'.split(),k=depth)
        for pos in (0,depth//2,depth):
            token=str(rng.randrange(100000,1000000))
            prompt=' '.join(words[:pos]+['The cargo code is '+token+'.']+words[pos:])
            cases.append(task(prompt+' Return only the cargo code.',exact=token))
    return cases

def evaluate(profile,cases,ask=chat):
    results=[]
    for i,c in enumerate(cases):
        answer,t,usage=ask(profile,c['messages'])
        results.append(dict(case=i,passed=valid(answer,c),seconds=t,prompt_tokens=usage.get('prompt_tokens')))
    return results

def quality(binary,model,reference,output,kind='caldera'):
    if kind=='caldera':
        args=['--model',model,'--kld','20','--kld-base',reference]
    elif kind=='llama':
        args=['-m',model,'--kl-divergence-base',reference,'--kl-divergence']
    else: raise ValueError(kind)
    if not Path(reference).is_file(): raise FileNotFoundError(reference)
    run=subprocess.run([binary,*args],capture_output=True,text=True,timeout=3600,check=True)
    save(output,dict(kind=kind,stdout=run.stdout,stderr=run.stderr))

def plan(nodes,jobs,now):
    """Simulate independent workers. Memory estimates include the entire new model."""
    from copy import deepcopy
    pool=deepcopy(nodes)
    scheduled=[]
    pending=list(jobs)
    while pending:
        choices=[]
        for i,j in enumerate(pending):
            for name,n in pool.items():
                if n.get('busy') or n.get('pressure') or name not in j['allowed']: continue
                model=j['model']
                if model not in n['load_s']: continue
                if j['vram']>n['budget_vram'] or j['ram']>n['budget_ram']: continue
                warm=model==n.get('resident')
                cost=0 if warm else n['load_s'][model]
                rank=j.get('priority',1)+(now-j['queued'])//60
                choices.append((-rank,cost,j['queued'],i,name))
        if not choices: break
        _,cost,_,i,name=min(choices)
        j=pending.pop(i)
        pool[name]['busy']=True
        scheduled.append(dict(worker=name,job=j['id'],load_seconds=cost))
    return dict(scheduled=scheduled,waiting=[j['id'] for j in pending])

def main():
    import argparse
    parser=argparse.ArgumentParser()
    parser.add_argument('config',type=Path)
    parser.add_argument('report',type=Path)
    args=parser.parse_args()
    if args.report.exists(): parser.error('choose a new report file')
    cfg=json.loads(args.config.read_text())
    action=cfg.pop('action')
    if action=='benchmark': return benchmark(output=args.report,**cfg)
    if action=='quality': return quality(output=args.report,**cfg)
    if action in ('optimize','evaluate') and 'cases' not in cfg: cfg['cases']=suite()
    fn={'optimize':optimize,'evaluate':evaluate,'cache':cache_probe,'plan':plan,'telemetry':telemetry}[action]
    save(args.report,fn(**cfg))

if __name__=='__main__': main()
