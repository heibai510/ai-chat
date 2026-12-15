"""Standalone offline chart from the measured CSV."""
import csv,json
from pathlib import Path
root=Path(__file__).resolve().parent
def load(name):
    with (root/name).open(encoding='utf-8-sig') as f:
        return [{k:float(v) for k,v in row.items()} for row in csv.DictReader(f)]
data=[load('summary.csv')]+[[v for v in load('rounds.csv') if v['round']==r] for r in (1,2,3)]
html="""<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Embedding 批量推理实测</title>
<style>
body{background:#f3f6f9;color:#102c43;margin:5vw auto;padding:0 4vw;max-width:980px;font:16px/1.7 system-ui}
small{color:#466476;letter-spacing:.04em}
main{padding:clamp(12px,3vw,35px);background:white;border-radius:16px;margin:18px auto}
h1{font-size:clamp(23px,4vw,34px);margin:4px 0}
button{font:inherit;border:none;border-radius:8px;padding:6px 12px;color:#36516c;background:#e6eef5;cursor:pointer}
button.active{background:#103e5a;color:white}
.row{display:grid;grid-template-columns:10% 43% 43%;gap:2%;margin:15px 0;align-items:center;font-variant-numeric:tabular-nums}
.bar{height:12px;background:#edf2f6;border-radius:4px}
.bar div{background:#008577;height:100%;border-radius:4px}
.bar .t{background:#cd652c}
#foot,p{color:#435a70;font-size:14px}
@media(max-width:600px){.row{font-size:13px}button{padding:4px;font-size:14px}}
</style>
<small>AI-CHAT　/　BGE-SMALL-ZH-V1.5　/　2026.12.15</small>
<h1>每批多放几条，吞吐和等待如何变化？</h1>
<p>阿里云双核 CPU · 30 字中文输入 · 1 个 HTTP 请求在途 · 每档 15 秒</p>
<nav><button>三轮中位数</button> <button>第一轮</button> <button>第二轮</button> <button>第三轮</button></nav>
<main>
<div class="row"><b>批量</b><b style="color:#008577">吞吐量（向量/秒）</b><b style="color:#b34b16">整批平均耗时（ms）</b></div>
<section></section><div id="foot"></div></main>
<p>每列从零开始，切换轮次保持同一刻度。各档都直接发送已备齐的文本，不含等待凑批时间。每个问题都要等整批返回才能拿到向量。</p>
<script>
const sets=DATA,btns=document.querySelectorAll('button');
function bar(n,k,c){const peak=Math.max(...sets.flat().map(r=>r[k]));return '<div>'+n.toFixed(2)+'<div class="bar"><div class="'+c+'" style="width:'+100*n/peak+'%"></div></div></div>'}
function show(i){
btns.forEach((b,j)=>{b.className=i===j?'active':'';b.setAttribute('aria-pressed',i===j)});
document.querySelector('section').innerHTML=sets[i].map(r=>'<div class="row"><b>'+r.batch+'</b>'+bar(r.vps,'vps','')+bar(r.mean_ms,'mean_ms','t')+'</div>').join('');
const best=sets[i].reduce((a,b)=>a.vps>b.vps?a:b);
document.querySelector('#foot').textContent='本视图最高吞吐量为每批 '+best.batch+' 条，相对单条提升 '+((best.vps/sets[i][0].vps-1)*100).toFixed(1)+'%，整批 P95 为 '+best.p95.toFixed(1)+' ms。';
}
btns.forEach((b,i)=>b.onclick=()=>show(i));show(0);
</script></html>"""
(root/'batch.html').write_text(html.replace('=DATA,','='+json.dumps(data)+','))

