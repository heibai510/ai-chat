"""仅对空闲的隔离候选服务执行。通过真实连接验证拒绝和断开清理。"""
import http.client
import json
import time
from test_embedding import post


def stats():
    client = http.client.HTTPConnection("127.0.0.1", 18080, timeout=3)
    client.request("GET", "/batch-stats")
    response = client.getresponse()
    data = json.load(response)
    client.close()
    return data


def enqueue(texts):
    client = http.client.HTTPConnection("127.0.0.1", 18080, timeout=5)
    client.request("POST", "/embed", json.dumps({"texts": texts}),
                   {"Content-Type": "application/json"})
    return client


def wait_for(predicate):
    for _ in range(150):
        s = stats()
        if predicate(s):
            return s
        time.sleep(.01)
    raise AssertionError(s)


if __name__ == "__main__":
    before = stats()
    initial = before["buckets"]["long"]
    active = enqueue(["长" * 510])
    clients = []
    try:
        wait_for(lambda s: s["buckets"]["long"]["calls"] > initial["calls"])
        for _ in range(2):
            clients.append(enqueue(["排队"] * 32))
        wait_for(lambda s: s["buckets"]["short"]["waiting"] == 64)
        post(18080, ["满队列"], 503)
    finally:
        for client in clients:
            client.close()
        active.close()
    after = wait_for(lambda s: s["buckets"]["short"]["waiting"] == 0)
    assert after["rejected_requests"] == before["rejected_requests"] + 1
    skipped = after["buckets"]["short"]["cancelled"] - before["buckets"]["short"]["cancelled"]
    assert skipped == 64, skipped
    post(18080, ["验证恢复"])
    print("PASS: HTTP 503, 64 cancelled, next HTTP 200")
