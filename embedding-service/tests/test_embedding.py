"""对比原服务与候选服务，使用 python3 tests/test_embedding.py。"""
import json
import math
import os
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor


def post(port, texts, status=200):
    req = urllib.request.Request(
        f"http://127.0.0.1:{port}/embed", json.dumps({"texts": texts}).encode(),
        {"Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as res:
            assert res.status == status
            body = json.load(res)
            assert body["count"] == len(texts) and body["dimension"] == 512
            return body["vectors"]
    except urllib.error.HTTPError as error:
        if error.code != status:
            raise


if __name__ == "__main__":
    candidate = int(os.getenv("TEST_PORT", 18080))
    original = int(os.getenv("REFERENCE_PORT", 8000))
    texts = ["红黑树怎么实现？", "  C++ io_uring API 示例\n你好🙂", "Test punctuation 中文 123.4",
             "一"*62, "二"*63, "三"*126, "四"*127, "五"*520, "多语言 Python!"]
    reference = [post(original, [t])[0] for t in texts]
    errors, scores = [], []

    def check(index, vector):
        ref = reference[index]
        assert len(vector) == len(ref) == 512
        errors.append(max(abs(a-b) for a, b in zip(ref, vector)))
        scores.append(sum(a*b for a, b in zip(ref, vector)) / (math.hypot(*ref)*math.hypot(*vector)))

    for indices in ([0, 1, 4, 2, 6, 3, 5, 7, 8, 0], [i % 4 for i in range(32)]):
        for i, v in zip(indices, post(candidate, [texts[i] for i in indices]), strict=True):
            check(i, v)
    with ThreadPoolExecutor(12) as pool:
        for i, vs in enumerate(pool.map(lambda s: post(candidate, [s]), texts * 2)):
            check(i % len(texts), vs[0])
    for xs, code in [([" "], 400), (["a"*8193], 400), ([], 422), (["a"]*33, 422)]:
        post(candidate, xs, code)
    print("vectors", len(errors), "max_abs", max(errors), "min_cos", min(scores))
    assert max(errors) < 1e-5 and min(scores) > 0.999999
