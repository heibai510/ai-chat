"""Build a standalone view for one matched pair of test runs."""
from pathlib import Path
import csv
import json

root = Path(__file__).resolve().parent
with (root/"summary.csv").open(encoding="utf-8-sig") as f:
    rows = list(csv.DictReader(f))
assert len(rows)==28
html="""<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Embedding · CPU 双后端对照</title>
<style>
body{margin:4vw auto;padding:0 4vw;max-width:930px;background:#f3f6f9;color:#12324a;font:16px/1.6 system-ui}
header{font-size:13px;color:#496679;letter-spacing:.05em}h1{font-size:clamp(22px,4vw,34px);margin:4px 0 12px}
button,select{cursor:pointer;border:none;color:inherit;border-radius:8px;background:#e3ebf2;padding:7px 12px;font:inherit;margin:3px}
[aria-pressed=true]{background:#12324a;color:white}
article{padding:3%;background:white;border-radius:14px;margin-top:16px}
section>div{display:grid;grid-template-columns:12% 55% 20% 13%;align-items:center;margin:18px 0;font-variant-numeric:tabular-nums}
b{font-weight:600}.legend{display:flex;gap:20px;font-size:14px}.legend b:before{display:inline-block;content:'';width:11px;height:11px;border-radius:50%;background:#7083ac;margin-right:6px}.legend b+b:before{background:#008574}
i{display:block;background:#7083ac;height:12px;margin:6px 0;border-radius:3px}i+i{background:#008574}
p,footer{color:#486576;font-size:14px}em{font-style:normal;text-align:right}strong{text-align:right;font-size:14px}
@media(max-width:580px){button,select{font-size:13px;padding:6px}section>div{grid-template-columns:14% 44% 22% 20%;font-size:13px}strong{font-size:12px}}
</style><header>AI-CHAT　/　BGE-SMALL-ZH-V1.5　/　2026.12.16</header>
<h1>两种推理后端在相同负载下的表现</h1>
<nav><button>固定 30 字</button><button>混合长度</button><button>混合 · 3 秒超时</button>
<select aria-label="指标"><option value="qps">成功 QPS</option><option value="mean_ms">平均延迟 ms</option><option value="p95">P95 ms</option><option value="peak_MiB">内存峰值 MiB</option><option value="cpu_pct">CPU %</option><option value="model_per_text_ms">模型摊销 ms/条</option></select></nav>
<article><div class="legend"><b>PyTorch</b><b>ONNX Runtime</b></div>
<section></section><p id="note"></p></article>
<footer>每档单轮 15 秒，每个 HTTP 请求一条文本。右侧百分比为 ONNX 相对 PyTorch 的指标变化。延迟仅统计成功请求。短、中、长文本混合占比约为 70%、20%、10%。</footer>
<script>
const rows=DATA;const buttons=document.querySelectorAll('button'), select=document.querySelector('select');let active=0;
function show(n){
active=n;buttons.forEach((b,i)=>b.setAttribute('aria-pressed',i===n));
const items=rows.filter(r=>r.kind===['30','0','deadline'][n]),field=select.value;
const max=Math.max(...items.map(r=>+r[field]))||1;
const get=(b,c)=>items.find(r=>r.backend===b&&r.concurrency==c);
document.querySelector('section').innerHTML=(n===2?[16,32]:[1,2,4,8,16,32]).map(c=>{
const a=+get('torch',c)[field],b=+get('onnx',c)[field];
return '<div><b>'+c+' 并发</b><div><i style="width:'+a/max*100+'%"></i><i style="width:'+b/max*100+'%"></i></div><em>'+a.toFixed(2)+'<br>'+b.toFixed(2)+'</em><strong>'+(b>a?'+':'')+((b/a-1)*100).toFixed(1)+'%</strong></div>'}).join('');
const a=get('torch',32),b=get('onnx',32);
document.getElementById('note').textContent=n===2?'32 并发成功数　PyTorch '+a.ok+'/'+a.total+'　ONNX '+b.ok+'/'+b.total:'32 并发超过 3 秒的请求　PyTorch '+a.over3s+'/'+a.total+'　ONNX '+b.over3s+'/'+b.total+'。本组超时上限为 30 秒。';
}
buttons.forEach((b,i)=>b.onclick=()=>show(i));select.onchange=()=>show(active);show(0)
</script></html>"""
(root/'onnx.html').write_text(html.replace('=DATA;', '='+json.dumps(rows)+';'))
