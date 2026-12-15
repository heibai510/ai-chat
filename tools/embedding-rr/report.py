from pathlib import Path
from statistics import mean, median
from math import ceil
import csv
import json

root = Path(__file__).resolve().parent
runs, buckets = [], []
for path in sorted((root/'run').glob('N*.json')):
    j = json.loads(path.read_text())
    n, c, r = (int(part[1:]) for part in path.stem.split('_'))
    typ = '固定' if n else '混合'
    results = sum(j['rows'], [])
    ok = [x for x in results if not x['Error']]
    times = sorted(x['MS'] for x in ok)
    assert len(results) == j['total'] and len(times) == j['ok']
    assert j['seconds'] >= 15 and len(set(x['ID'] for x in results)) == len(results)
    def percentile(p):
        return times[ceil(p * len(times)) - 1]
    calls, texts, tokens, slots = 0, 0, 0, 0
    groups = {'short': [], 'medium': [], 'long': []}
    for x in ok:
        i = int(x['ID'].split('-')[-1])
        length = len(j['inputs'][i % len(j['inputs'])])
        groups['short' if length <= 62 else 'medium' if length <= 126 else 'long'].append(x['MS'])
    for name, end in j['after']['buckets'].items():
        start = j['before']['buckets'][name]
        d = {k: v-start[k] for k, v in end.items()}
        assert end['waiting'] == start['waiting'] == 0
        assert d['failed_batches'] == d['cancelled'] == 0
        count = d['texts']
        assert count == len(groups[name])
        if not count:
            continue
        calls += d['calls']
        texts += count
        tokens += d['tokens']
        slots += d['slots']
        buckets.append(dict(kind=typ, concurrency=c, round=r, name=name, texts=count,
            calls=d['calls'], batch=count/d['calls'], wait_ms=d['wait_ms']/count,
            model_ms=d['inference_ms']/d['calls'], padding_pct=100*(1-d['tokens']/d['slots']),
            mean_ms=mean(groups[name]), over3s=sum(v>3000 for v in groups[name])))
    assert texts == len(times)
    runs.append(dict(kind=typ, concurrency=c, round=r, seconds=j['seconds'], requests=len(results),
        errors=len(results)-len(times), over3s=sum(v>3000 for v in times), qps=j['qps'],
        within3s_qps=sum(v<=3000 for v in times)/j['seconds'], mean_ms=mean(times),
        p50=percentile(.5), p95=percentile(.95), p99=percentile(.99), cpu=j['cpu'],
        peak_MiB=j['memory']/1048576, calls=calls, batch=texts/calls, padding_pct=100*(1-tokens/slots)))

def save(file, rows):
    with (root/file).open('w', encoding='utf-8-sig', newline='') as f:
        w = csv.DictWriter(f, fieldnames=rows[0])
        w.writeheader()
        w.writerows(rows)

def aggregate(rows, keys):
    out = []
    for combo in sorted(set(tuple(row[k] for k in keys) for row in rows)):
        group = [v for v in rows if tuple(v[k] for k in keys) == combo]
        row = dict(zip(keys, combo))
        row['rounds'] = len(group)
        for k in group[0]:
            if k in keys or k == 'round':
                continue
            fn = sum if k in ('requests','over3s','errors','calls','texts') else median
            row[k] = fn(x[k] for x in group)
        if 'qps' in row:
            for i in (1,2,3):
                row['r'+str(i)] = next((x['qps'] for x in group if x['round']==i), None)
        out.append(row)
    return out

summary = aggregate(runs, ['kind','concurrency'])
detail = aggregate(buckets, ['kind','concurrency','name'])
save('rounds.csv', runs)
save('buckets.csv', buckets)
save('summary.csv', summary)
save('bucket-summary.csv', detail)
def fmt(x):
    return f'{x:.2f}' if isinstance(x,float) else str(x)
def table(rows, head, fields):
    lines = ['|'+head+'|', '|'+'---|'*len(fields.split())]
    lines += ['|'+'|'.join(fmt(row[k]) for k in fields.split())+'|' for row in rows]
    return '\n'.join(lines)+'\n'
for x in summary:
    print(*(fmt(x[k]) for k in 'kind concurrency rounds qps mean_ms p95 over3s requests calls batch'.split()))
print('合计',len(runs),*(sum(x[k] for x in runs) for k in ('requests','errors','calls','over3s')))
if len(runs)==36:
    assert all(x['rounds']==3 for x in summary)
    doc=''
    for kind in ['固定','混合']:
        items=[v for v in summary if v['kind']==kind]
        doc+='\n## '+kind+'长度 HTTP 性能\n\n'
        doc+=table(items,'并发|成功 QPS|3 秒内 QPS|平均 ms|P50|P95|P99|超 3 秒|总请求|错误|CPU %|内存峰值 MiB',
                    'concurrency qps within3s_qps mean_ms p50 p95 p99 over3s requests errors cpu peak_MiB')
        doc+='\n'+table(items,'并发|第一轮 QPS|第二轮|第三轮|推理次数|平均批量|填充比例 %',
                    'concurrency r1 r2 r3 calls batch padding_pct')
        doc+='\n### 各队列统计\n\n'
        doc+=table(sorted([v for v in detail if v['kind']==kind],key=lambda v:(v['concurrency'],['short','medium','long'].index(v['name']))),
             '并发|队列|文本数|推理次数|平均批量|平均排队 ms|整批推理 ms|平均请求 ms|填充 %|超 3 秒',
             'concurrency name texts calls batch wait_ms model_ms mean_ms padding_pct over3s')
    (root/'tables.md').write_text(doc)
