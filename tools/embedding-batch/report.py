from pathlib import Path
from collections import defaultdict,Counter
from statistics import median,mean
import csv,json,math,sys
root=Path(__file__).resolve().parent
run=root/"run"
def pct(values,p):
    return sorted(values)[math.ceil(len(values)*p)-1] if values else None
def avg(values):
    return mean(values) if values else None
def stages(x):
    def d(a,b):
        return (x[b]-x[a])/1e6
    tok=d('tokenize0','tokenize1')
    trans=d('transformer0','transformer1')
    post=d('pool0','pool1')+d('norm0','norm1')
    encode=d('acquired','encoded')
    return dict(tokens=x['tokens'],dispatch=d('start','handler'),validate=d('handler','wait'),lock=d('wait','acquired'),
                tokenize=tok,transformer=trans,pool=d('pool0','pool1'),normalize=d('norm0','norm1'),other_encode=encode-tok-trans-post,encode=encode,
                build=d('encoded','response'),serialize=d('response','headers'),send=d('headers','end'),asgi=d('start','end'))
data={}
for line in (run/'stages.jsonl').read_text().splitlines():
    x=json.loads(line)
    if not x['id'].startswith("B"):continue
    assert x['batch']==int(x['id'].split('_')[0][1:]) and x['tokens']==32
    assert x['id'] not in data
    data[x['id']]=stages(x)
groups=defaultdict(list)
rows=[]
for path in sorted(run.glob("B*_R*.json")):
    j=json.loads(path.read_text())
    b=j['batch']
    r=int(path.stem.split('_R')[1])
    assert len(set(j['inputs']))==32 and all(len(x)==30 for x in j['inputs'])
    results=j['rows'][0]
    valid=[x for x in results if not x['Error']]
    times=[x['MS'] for x in valid]
    assert len(valid)==j['ok'] and len(results)==j['total'] and j['seconds']>=15
    samples=[data[x['ID']] for x in valid]
    assert all(abs(s['encode']+s['lock']-x['Server'])<1 for x,s in zip(valid,samples))
    v=dict(batch=b,round=r,seconds=j['seconds'],http=j['qps'],vps=j['vps'],mean_ms=mean(times),p50=pct(times,.5),p95=pct(times,.95),p99=pct(times,.99),max_ms=max(times),cost_ms=1000/j['vps'],cpu=j['cpu'],MiB=j['memory']/1048576,
        requests=len(results),vectors=len(valid)*b,errors=len(results)-len(valid),over3s=sum(x['MS']>3000 for x in results))
    for k in samples[0]:
        v[k]=mean(s[k] for s in samples)
    groups[b].append(v)
    rows.append(v)
def save(name,records):
    with (root/name).open('w',encoding='utf-8-sig',newline='') as f:
        w=csv.DictWriter(f,fieldnames=records[0].keys())
        w.writeheader()
        w.writerows(records)
if not rows:sys.exit('No samples')
save('rounds.csv',sorted(rows,key=lambda v:(v['batch'],v['round'])))
combined=[]
for b in sorted(groups):
    a=groups[b]
    out={k:(sum if k in ('requests','vectors','errors','over3s') else median)(x[k] for x in a) for k in a[0] if k!='round'}
    out['gain']=100*(out['vps']/median(x['vps'] for x in groups[1])-1)
    for v in a:out['r'+str(v['round'])]=v['vps']
    for r in range(1,4):out.setdefault('r'+str(r),None)
    combined.append(out)
    print(b,len(a),*(round(out[k],3) for k in 'http vps gain mean_ms p95 cpu MiB errors over3s'.split()))
save('summary.csv',combined)
if len(rows)!=18:sys.exit(0)
assert all(len(a)==3 for a in groups.values())
assert len(data)==sum(x['requests']-x['errors'] for x in combined)
lines=[]
def table(title,head,keys):
    lines.extend(['## '+title,'','|'+head+'|','|'+'---|'*len(keys.split())])
    for x in combined:
        lines.append('|'+'|'.join(f'{x[k]:.3f}' if isinstance(x[k],float) else str(x[k]) for k in keys.split())+'|')
    lines.append('')
table("吞吐与整批延迟","批量|HTTP QPS|向量/秒|较单条提升 %|整批均值 ms|P50|P95|P99|摊销 ms/向量","batch http vps gain mean_ms p50 p95 p99 cost_ms")
table("三轮向量吞吐量及资源消耗","批量|第一轮|第二轮|第三轮|CPU %|内存峰值 MiB|总请求|有效向量|错误|超过 3 秒","batch r1 r2 r3 cpu MiB requests vectors errors over3s")
table("模型分段耗时（每批毫秒）","批量|分词预处理|Transformer|CLS 池化|归一化模块|其他编码|编码合计","batch tokenize transformer pool normalize other_encode encode")
table("HTTP 服务端分段耗时（每批毫秒）","批量|解析及调度|校验|等锁|编码|构造响应|序列化及框架|发送收尾|服务总计","batch dispatch validate lock encode build serialize send asgi")
(root/'tables.md').write_text('\n'.join(lines)+'\n')
print("TOTAL",*(sum(x[k] for x in rows) for k in ("requests","vectors","errors","over3s")),max(x["max_ms"] for x in rows))

