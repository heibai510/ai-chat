import csv
import json
from pathlib import Path
from statistics import mean
from math import ceil

base = Path(__file__).resolve().parent
run = base/'run'
rows, pairs = [], {}
for file in sorted(run.glob('*_*_*.json')):
    backend, kind, c = file.stem.split('_')
    if kind == 'drain':
        continue
    r = json.loads(file.read_text())
    before, after = r['before'], r['after']
    if kind == 'deadline':
        after = json.loads((run/f'{backend}_drain_{c}.json').read_text())
    records = sum(r['rows'], [])
    durations = sorted(x['MS'] for x in records if not x['Error'])
    assert r['ok'] == len(durations) and len(records) == r['total'] and r['seconds'] >= 15
    def pct(p):
        return durations[ceil(len(durations)*p)-1] if durations else None
    def change(k):
        return sum(end[k]-before['buckets'][b][k] for b,end in after['buckets'].items())
    assert change('waiting') == change('failed_batches') == 0
    texts, calls = change('texts'), change('calls')
    if kind != 'deadline':
        assert texts == len(durations)
    out = dict(backend=backend, kind=kind, concurrency=int(c), seconds=r['seconds'],
               total=r['total'], ok=r['ok'], errors=r['total']-r['ok'],
               over3s=sum(x['MS']>3000 for x in records), qps=r['qps'],
               within3s_qps=sum(t<=3000 for t in durations)/r['seconds'],
               mean_ms=mean(durations) if durations else None, p50=pct(.5), p95=pct(.95), p99=pct(.99),
               cpu_pct=r['cpu'], peak_MiB=r['memory']/1048576, calls=calls,
               batch=texts/calls, padding_pct=100*(1-change('tokens')/change('slots')),
               prepare_ms=change('prepare_ms')/texts, wait_ms=change('wait_ms')/texts,
               model_batch_ms=change('model_ms')/calls, model_per_text_ms=change('model_ms')/texts,
               post_batch_ms=change('post_ms')/calls, worker_batch_ms=change('inference_ms')/calls,
               cancelled=change('cancelled'))
    rows.append(out)
    pairs.setdefault((kind,int(c)),{})[backend]=out
def fmt(value):
    if value is None: return '—'
    return f'{value:.3f}' if isinstance(value,float) else str(value)
with (base/'summary.csv').open('w',encoding='utf-8-sig',newline='') as f:
    w=csv.DictWriter(f,fieldnames=rows[0].keys())
    w.writeheader()
    w.writerows(rows)
lines=[]
for kind,title in [('30','固定 30 字'),('0','混合长度'),('deadline','混合长度与真实 3 秒客户端超时')]:
    lines += ['## '+title,'','|并发|Torch QPS|ONNX QPS|变化|Torch P95 ms|ONNX P95 ms|Torch 成功/总数|ONNX 成功/总数|Torch 超 3 秒|ONNX 超 3 秒|','|---|---|---|---|---|---|---|---|---|---|']
    table=[]
    for (typ,c),v in sorted(pairs.items()):
        if typ!=kind or len(v)!=2: continue
        a,b=v['torch'],v['onnx']
        gain=100*(b['qps']/a['qps']-1)
        line=f"|{c}|{a['qps']:.2f}|{b['qps']:.2f}|{gain:+.1f}%|{fmt(a['p95'])}|{fmt(b['p95'])}|{a['ok']}/{a['total']}|{b['ok']}/{b['total']}|{a['over3s']}|{b['over3s']}|"
        print(kind,line)
        lines.append(line)
        for z in [a,b]:
            table.append('|'+'|'.join(fmt(z[k]) for k in 'backend concurrency mean_ms p50 p99 cpu_pct peak_MiB calls batch padding_pct prepare_ms wait_ms model_batch_ms model_per_text_ms post_batch_ms'.split())+'|')
    lines+=['','|后端|并发|平均 ms|P50|P99|CPU %|峰值 MiB|推理次数|平均批量|填充 %|分词/条|排队/条|模型/批|模型摊销/条|结果转换/批|','|'+'---|'*15]+table+['']
(base/'tables.md').write_text('\n'.join(lines))
print('groups',len(rows))
for category in [False, True]:
    for backend in ('torch','onnx'):
        part=[x for x in rows if (x['kind']=='deadline')==category and x['backend']==backend]
        if part: print(category,backend,*(sum(x[k] for x in part) for k in ['total','ok','errors','over3s']))
