"""Compare both backends, including ONNX queries against the original index."""
from concurrent.futures import ThreadPoolExecutor
import json
import math
from pathlib import Path
from urllib.request import Request, urlopen

docs = """红黑树插入节点后如何调整颜色
怎样通过旋转保持平衡二叉树的高度
讲解哈希表的冲突处理方式
如何配置数据库主从同步
什么是语义缓存
如何实现向量数据库的近似检索
如何排查网络连接超时
使用协程实现并发请求
怎样训练中文分词模型
怎么计算三角形的面积
如何使用二分查找
动态规划求最长公共子序列
周末带孩子去哪里旅游
早饭吃什么更有营养
怎么用英语写一封求职信
如何申请大学奖学金
如何快速学会弹吉他
下雨天开车要注意什么
如何优化大模型首字响应延迟
如何判断向量是否归一化
如何为容器限制内存使用量
什么是操作系统的虚拟内存
如何证明勾股定理
怎样减少批量推理的填充开销""".splitlines()
queries = """如何调整红黑树插入后的颜色
二叉树旋转操作
哈希冲突怎么处理
主从数据库怎么配置
语义缓存是什么意思
如何检索相似向量
网络请求超时应该怎么定位
协程如何提高并发
分词的实现方式
三角形面积计算公式
二分查找的实现原理
最长公共子序列的解法
亲子游怎么安排
健康的早餐
求职信英文写法
学校资助的申请条件
吉他初学者如何练习
雨天行车
怎样缩短大模型首次输出时间
向量归一化如何验证
Docker内存限制
虚拟内存
毕达哥拉斯定理证明
Padding浪费怎么减少
怎样炒土豆丝
用法语说我爱你
海水为什么是咸的
如何制作一个漂亮的纸风筝
空调为什么会漏水
月亮有多大""".splitlines()


def embed(port, texts):
    req = Request(f"http://127.0.0.1:{port}/embed", json.dumps({"texts": texts}).encode(),
                  {"Content-Type":"application/json"})
    with urlopen(req, timeout=30) as response:
        vectors = json.load(response)["vectors"]
    assert len(vectors)==len(texts)
    for v in vectors:
        assert len(v)==512 and abs(math.hypot(*v)-1)<1e-5
    return vectors


def cos(a,b):
    return sum(x*y for x,y in zip(a,b))/(math.hypot(*a)*math.hypot(*b))


def search(qs, ds):
    return [[cos(q,d) for d in ds] for q in qs]


def rank(row,k):
    return sorted(range(len(row)), key=row.__getitem__, reverse=True)[:k]


def compare(a,b):
    diff=max(abs(x-y) for r,s in zip(a,b) for x,y in zip(r,s))
    return {"max_score_difference":diff,
            "top1_changes":sum(rank(r,1)!=rank(s,1) for r,s in zip(a,b)),
            "top5_order_changes":sum(rank(r,5)!=rank(s,5) for r,s in zip(a,b)),
            "hit_changes":sum((max(r)>.7)!=(max(s)>.7) for r,s in zip(a,b)),
            "pair_threshold_changes":sum((x>.7)!=(y>.7) for r,s in zip(a,b) for x,y in zip(r,s))}


if __name__=="__main__":
    boundary=["一"*i for i in [1,61,62,63,125,126,127,509,510,511,700]]
    extra=["C++ 红黑树！", " hello\n世界 ","复用缓存🙂"]
    def encode(port):
        return embed(port,docs), embed(port,queries), embed(port,boundary+extra)
    d,q,e=encode(18081)
    od,oq,oe=encode(18080)
    one=d+q+e
    two=od+oq+oe
    orig=search(q,d)
    result={"vectors":len(one),"queries":len(q),"docs":len(d),
            "hits":sum(max(row)>.7 for row in orig),
            "closest_to_threshold":min((x for row in orig for x in row),key=lambda x:abs(x-.7)),
            "max_abs":max(abs(x-y) for a,b in zip(one,two) for x,y in zip(a,b)),
            "min_cos":min(cos(a,b) for a,b in zip(one,two)),
            "original_index":compare(orig,search(oq,d)),
            "converted_index":compare(orig,search(oq,od))}
    print(json.dumps(result,indent=2))
    assert result["max_abs"]<1e-5 and result["min_cos"]>.999999
    for key in ["original_index","converted_index"]:
        assert not any(v for k,v in result[key].items() if k.endswith("changes"))
