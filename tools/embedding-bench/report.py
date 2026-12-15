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
                tokenize=tok,transformer=trans,pool_norm=post,other_encode=encode-tok-trans-post,encode=encode,
                build=d('encoded','response'),serialize=d('response','headers'),send=d('headers','end'),asgi=d('start','end'))
data={}
with (run/'stages.jsonl').open() as f:
    for line in f:
        if not line.endswith('\n'):continue
        row=json.loads(line)
        if 'encoded' in row:
            assert row['id'] not in data
            data[row['id']]=stages(row)
groups=defaultdict(list)
errs=Counter()
for path in sorted(run.glob('E*.json')):
    j=json.loads(path.read_text())
    e,c,n,r=path.stem.split('_')
    rows=sum(j['rows'],[])
    ok=[x for x in rows if not x['Error']]
    errs.update(x['Error'] for x in rows if x['Error'])
    assert len(rows)==j['total'] and len(ok)==j['ok']
    assert all(x['ID'] in data for x in ok)
    assert all(len(s)==int(n) for s in j['inputs'])
    lat=[x['MS'] for x in ok]
    server=[data[x['ID']] for x in rows if x['ID'] in data]
    assert all(x['tokens']==int(n)+2 for x in server)
    summary=dict(group=e,concurrency=int(c),chars=int(n),round=int(r),seconds=j['seconds'],total=len(rows),success=len(ok),
        encoded=len(server),qps=j['qps'],error_pct=100*(1-len(ok)/len(rows)),mean_ms=avg(lat),p50=pct(lat,.5),p95=pct(lat,.95),
        p99=pct(lat,.99),all_p95=pct([x['MS'] for x in rows],.95),cpu_pct=j['cpu'],peak_MiB=j['memory']/1048576)
    for k in next(iter(data.values())):
        summary[k]=avg([x[k] for x in server])
    groups[(e,int(c),int(n))].append(summary)

def fmt(x):
    if x is None:return '—'
    if isinstance(x,float):return f'{x:.3f}'
    return str(x)
def middle(a,k):
    vals=[x[k] for x in a]
    return median(vals) if None not in vals else None
def write_csv(file,rows):
    with (root/file).open('w',encoding='utf-8-sig',newline='') as f:
        w=csv.DictWriter(f,fieldnames=rows[0].keys())
        w.writeheader()
        w.writerows(rows)
allrows=[x for g in sorted(groups) for x in groups[g]]
if not allrows:sys.exit('No measured groups')
write_csv('rounds.csv',allrows)
combined=[]
for key in sorted(groups):
    a=groups[key]
    v={k:middle(a,k) for k in a[0] if k not in ('round','total','success','encoded','seconds','error_pct')}
    v.update(rounds=len(a),total=sum(x['total'] for x in a),success=sum(x['success'] for x in a),encoded=sum(x['encoded'] for x in a))
    v['error_pct']=100*(1-v['success']/v['total'])
    combined.append(v)
    print(key,len(a),*[fmt(v[k]) for k in ['qps','p95','error_pct','lock','encode']])
write_csv('summary.csv',combined)
print('errors',errs.most_common(3))
lines=[]
def table(head,keys,items):
    lines.extend(['|'+head+'|','|'+'---|'*len(keys)])
    for row in items:lines.append('|'+'|'.join(fmt(row[k]) for k in keys)+'|')
    lines.append('')
lines+=['## HTTP 性能','','时间单位为毫秒。成功请求用于计算延迟，全部请求用于计算错误率。CPU 按单逻辑核 100% 计，双核上限约 200%。内存取容器 memory.current，每 200 ms 采样，包含页缓存。','']
for e,title in [('E1','串行基线'),('E2','并发阶梯'),('E3','文本长度')]:
    lines+=['### '+e+' '+title,'']
    table('并发|字数|Token|成功 QPS|均值|P50|P95|P99|CPU %|峰值 MiB|错误 %',
        'concurrency chars tokens qps mean_ms p50 p95 p99 cpu_pct peak_MiB error_pct'.split(),[x for x in combined if x['group']==e])
lines+=['## 服务端分段均值（ms）','','统计每组已完成编码的请求，包括客户端超时后仍完成的编码。各列独立取三轮中位数。编码总计包含分词、Transformer、池化与归一化模块、其他编码开销，不能重复相加。','']
table('组|并发|字数|解析及调度|校验|等锁|分词预处理|Transformer|池化及归一化|其他编码|编码总计|响应构造|序列化及框架|发送|服务总计',
    'group concurrency chars dispatch validate lock tokenize transformer pool_norm other_encode encode build serialize send asgi'.split(),combined)
lines+=['## 三轮计数与波动','','服务端完成编码后仍可能因客户端超时而无法交付。请求总数、成功数、编码数为三轮合计。','']
for v in combined:
    for i,x in enumerate(groups[(v['group'],v['concurrency'],v['chars'])],1):v['r'+str(i)]=x['qps']
    for i in range(1,4):v.setdefault('r'+str(i),None)
table('组|并发|字数|请求总数|客户端成功|服务端编码|第一轮 QPS|第二轮 QPS|第三轮 QPS','group concurrency chars total success encoded r1 r2 r3'.split(),combined)
lines+=['错误分布','']+['- '+str(n)+' 次 '+repr(err) for err,n in errs.items()]
if not errs:lines.append('无错误。')
(root/'tables.md').write_text('\n'.join(lines)+'\n')

