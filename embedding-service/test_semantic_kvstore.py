import json
import socket
import time

import httpx


EMBEDDING_URL = "http://127.0.0.1:8000"
QDRANT_URL = "http://127.0.0.1:6333"
COLLECTION = "ai_chat_questions_bge_small_zh_v15"

KVSTORE_HOST = "127.0.0.1"
KVSTORE_PORT = 2000
KVSTORE_KEY_PREFIX = "ai_chat_service_"


def require_http_ok(response: httpx.Response, stage: str):
    if response.is_success:
        return

    raise RuntimeError(
        f"{stage} failed: "
        f"status={response.status_code} "
        f"body={response.text}"
    )


def receive_exact(sock: socket.socket, length: int) -> bytes:
    data = bytearray()

    while len(data) < length:
        chunk = sock.recv(length - len(data))

        if not chunk:
            raise RuntimeError("KVStore connection closed unexpectedly")

        data.extend(chunk)

    return bytes(data)


def receive_line(sock: socket.socket) -> bytes:
    data = bytearray()

    while True:
        byte = receive_exact(sock, 1)
        data.extend(byte)

        if data.endswith(b"\r\n"):
            return bytes(data[:-2])


def kvstore_get(key: str) -> str | None:
    key_bytes = key.encode("utf-8")

    # 使用RESP协议构造：GET <key>
    request = (
        b"*2\r\n"
        b"$3\r\n"
        b"GET\r\n"
        + f"${len(key_bytes)}\r\n".encode("ascii")
        + key_bytes
        + b"\r\n"
    )

    with socket.create_connection(
        (KVSTORE_HOST, KVSTORE_PORT),
        timeout=3.0,
    ) as sock:
        sock.settimeout(3.0)
        sock.sendall(request)

        reply_type = receive_exact(sock, 1)

        if reply_type == b"$":
            length = int(receive_line(sock))

            if length == -1:
                return None

            value = receive_exact(sock, length)
            terminator = receive_exact(sock, 2)

            if terminator != b"\r\n":
                raise RuntimeError("invalid KVStore bulk-string terminator")

            return value.decode("utf-8")

        if reply_type == b"-":
            message = receive_line(sock).decode("utf-8", errors="replace")
            raise RuntimeError(f"KVStore error: {message}")

        raise RuntimeError(
            f"unexpected KVStore reply type: {reply_type!r}"
        )


query_text = "我国首都是哪座城市？"

with httpx.Client(timeout=30.0, trust_env=False) as client:
    # 生成当前问题的查询向量。
    embedding_started = time.perf_counter()

    embedding_response = client.post(
        f"{EMBEDDING_URL}/embed",
        json={
            "texts": [query_text],
            "type": "query",
        },
    )
    require_http_ok(embedding_response, "query embedding")

    embedding_ms = (time.perf_counter() - embedding_started) * 1000.0
    query_vector = embedding_response.json()["vectors"][0]

    # 从Qdrant取最相似的一条历史问题。
    qdrant_started = time.perf_counter()

    qdrant_response = client.post(
        f"{QDRANT_URL}/collections/{COLLECTION}/points/query",
        json={
            "query": query_vector,
            "limit": 1,
            "with_payload": True,
            "with_vector": False,
        },
    )
    require_http_ok(qdrant_response, "qdrant query")

    qdrant_ms = (time.perf_counter() - qdrant_started) * 1000.0

    result = qdrant_response.json()["result"]

    if isinstance(result, dict):
        hits = result.get("points", [])
    else:
        hits = result

    if not hits:
        raise RuntimeError("Qdrant returned no semantic result")

    best = hits[0]
    payload = best.get("payload") or {}
    answer_id = payload.get("answer_id")

    if not answer_id:
        raise RuntimeError("Qdrant result has no answer_id")

    kvstore_key = KVSTORE_KEY_PREFIX + answer_id

    # 根据Qdrant返回的answer_id读取真正回答。
    kvstore_started = time.perf_counter()
    raw_value = kvstore_get(kvstore_key)
    kvstore_ms = (time.perf_counter() - kvstore_started) * 1000.0

    if raw_value is None:
        raise RuntimeError(
            f"KVStore key does not exist: {kvstore_key}"
        )

    message = json.loads(raw_value)
    answer = message["message"]["content"]

    print("SEMANTIC_KVSTORE_QUERY_OK")
    print("query =", query_text)
    print("matched_question =", payload.get("question"))
    print("score =", best["score"])
    print("answer_id =", answer_id)
    print("kvstore_key =", kvstore_key)
    print("answer =", answer)
    print()
    print("embedding_http_ms =", round(embedding_ms, 3))
    print("qdrant_http_ms =", round(qdrant_ms, 3))
    print("kvstore_get_ms =", round(kvstore_ms, 3))
    print(
        "retrieval_total_ms =",
        round(embedding_ms + qdrant_ms + kvstore_ms, 3),
    )

    if answer_id != "answer-capital":
        raise RuntimeError(
            f"unexpected answer_id={answer_id}"
        )

    if "北京" not in answer:
        raise RuntimeError(
            f"unexpected answer={answer}"
        )

    print()
    print("END_TO_END_SEMANTIC_TEST_OK")
