"""Generate a self-contained comparison from summary.csv."""
import csv
import json
from pathlib import Path

root = Path(__file__).resolve().parent
with (root/'summary.csv').open(encoding='utf-8-sig') as f:
    data = list(csv.DictReader(f))
html = """<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Embedding 轮询调度对比</title><style>
body{font:16px/1.6 system-ui;color:#12344b;background:#f4f7fa;max-width:940px;margin:5vw auto;padding:0 3%}
h1{font-size:clamp(22px,4vw,34px);margin:6px 0}
small,p{color:#516a7c}
button{font:inherit;border:none;padding:8px 16px;margin:6px 6px 10px 0;border-radius:9px;cursor:pointer;color:inherit;background:#dce8f0}
button[aria-pressed=true]{background:#183c55;color:white}
main{background:white;padding:3%;border-radius:16px}
.row{display:grid;grid-template-columns:10% 34% 34% 16%;gap:2%;margin:14px 0;align-items:center;font-variant-numeric:tabular-nums}
.track{background:#edf2f6;position:relative;border-radius:4px;height:11px;overflow:hidden}
.track i{display:block;background:#008577;height:100%}
.track .delay{background:#cf7138}
.track u{position:absolute;left:60%;height:100%;border-left:2px dashed #862820;top:0}
@media(max-width:620px){.row{font-size:13px}}
</style>
<small>AI-CHAT　/　三级分桶与轮询调度　/　2026-12-15</small>
<h1>并发增加时，吞吐量和等待时间怎么变？</h1>
<p>单请求单文本 · 每档 15 秒 × 3 轮 · 性能列取三轮中位数</p>
<nav><button>固定 30 字</button><button>混合长度</button></nav>
<main><div class="row"><b>并发</b><b>成功 QPS</b><b>P95（毫秒）</b><b>平均批量</b></div><section></section>
<small>红线为 cached-api 的 3 秒超时。主测试客户端等待上限为 30 秒。</small>
<p id="note"></p></main>
<p>混合负载按短、中、长文本约 7∶2∶1 发出。超过 3 秒的次数按三轮合计，实际断连复测另见报告。</p>
<script>
const data=INPUT;
const btns=document.querySelectorAll('button');
function bar(value,limit,flag){
return '<div>'+Number(value).toFixed(2)+'<div class="track"><i class="'+(flag?'delay':'')+'" style="width:'+value/limit*100+'%"></i>'+(flag?'<u></u>':'')+'</div></div>'}
function show(n){
btns.forEach((b,i)=>b.setAttribute('aria-pressed',i===n));
const rows=data.filter(v=>v.kind===['固定','混合'][n]);
document.querySelector('section').innerHTML=rows.map(v=>'<div class="row"><b>'+v.concurrency+'</b>'+bar(v.qps,35,false)+bar(v.p95,5000,true)+'<div>'+Number(v.batch).toFixed(2)+'</div></div>').join('');
const high=rows[5];
document.querySelector('#note').textContent='32 并发下，'+high.requests+' 个请求中有 '+high.over3s+' 个耗时超过 3 秒。';
}
btns.forEach((b,i)=>b.onclick=()=>show(i));show(0)
</script></html>"""
(root/'rr.html').write_text(html.replace("=INPUT;", "="+json.dumps(data)+";"))
