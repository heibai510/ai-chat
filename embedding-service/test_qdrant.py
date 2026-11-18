import time

import httpx


EMBEDDING_URL = "http://127.0.0.1:8000"
QDRANT_URL = "http://127.0.0.1:6333"
COLLECTION = "ai_chat_questions_bge_small_zh_v15"


# 这三条数据模拟已经产生过的历史问答。
# Qdrant只保存问题向量和定位信息，完整回答以后仍由KVStore保存。
records = [
    {
        "id": 1,
        "question": "中国的首都是哪里",
        "answer_id": "answer-capital",
    },
    {
        "id": 2,
        "question": "Linux中的epoll有什么作用",
        "answer_id": "answer-epoll",
    },
    {
        "id": 3,
        "question": "红烧肉怎么制作",
        "answer_id": "answer-cooking",
    },
]


def require_ok(response: httpx.Response, stage: str):
    if response.is_success:
        return

    raise RuntimeError(
        f"{stage} failed: "
        f"status={response.status_code} "
        f"body={response.text}"
    )


# trust_env=False表示访问本机服务时不经过Windows代理。
with httpx.Client(timeout=60.0, trust_env=False) as client:
    # 第一步：把历史问题作为document生成向量。
    embed_response = client.post(
        f"{EMBEDDING_URL}/embed",
        json={
            "texts": [record["question"] for record in records],
            "type": "document",
        },
    )
    require_ok(embed_response, "document embedding")

    embed_result = embed_response.json()
    vectors = embed_result["vectors"]

    if len(vectors) != len(records):
        raise RuntimeError(
            f"unexpected vector count: {len(vectors)}"
        )

    # 第二步：为每条向量构造一个Qdrant Point。
    points = []

    for record, vector in zip(records, vectors):
        if len(vector) != 512:
            raise RuntimeError(
                f"record={record['id']} "
                f"unexpected dimension={len(vector)}"
            )

        points.append(
            {
                "id": record["id"],
                "vector": vector,
                "payload": {
                    "question": record["question"],
                    "answer_id": record["answer_id"],
                    "user_id": "demo-user",
                    "visibility": "private",
                    "embedding_model": "BAAI/bge-small-zh-v1.5",
                },
            }
        )

    # wait=true表示等待Qdrant真正完成本次写入后再返回。
    upsert_started = time.perf_counter()

    upsert_response = client.put(
        f"{QDRANT_URL}/collections/{COLLECTION}/points",
        params={"wait": "true"},
        json={"points": points},
    )
    require_ok(upsert_response, "qdrant upsert")

    upsert_ms = (time.perf_counter() - upsert_started) * 1000.0

    print("UPSERT_OK")
    print("inserted_points =", len(points))
    print("document_embedding_ms =", embed_result["elapsed_ms"])
    print("qdrant_upsert_ms =", round(upsert_ms, 3))
    print()

    # 第三步：为新问题生成query向量。
    query_text = "我国首都是哪座城市？"

    query_embed_response = client.post(
        f"{EMBEDDING_URL}/embed",
        json={
            "texts": [query_text],
            "type": "query",
        },
    )
    require_ok(query_embed_response, "query embedding")

    query_embed_result = query_embed_response.json()
    query_vector = query_embed_result["vectors"][0]

    if len(query_vector) != 512:
        raise RuntimeError(
            f"unexpected query dimension={len(query_vector)}"
        )

    # 第四步：到Qdrant查询最相似的三个历史问题。
    query_started = time.perf_counter()

    query_response = client.post(
        f"{QDRANT_URL}/collections/{COLLECTION}/points/query",
        json={
            "query": query_vector,
            "limit": 3,
            "with_payload": True,
            "with_vector": False,
        },
    )
    require_ok(query_response, "qdrant query")

    query_http_ms = (time.perf_counter() - query_started) * 1000.0
    query_body = query_response.json()
    result = query_body["result"]

    # 不同Qdrant版本的Query API可能返回result.points。
    if isinstance(result, dict):
        hits = result.get("points", [])
    else:
        hits = result

    print("QUERY_OK")
    print("query_text =", query_text)
    print("query_embedding_ms =", query_embed_result["elapsed_ms"])
    print("qdrant_query_http_ms =", round(query_http_ms, 3))
    print("result_count =", len(hits))
    print()

    for rank, hit in enumerate(hits, start=1):
        payload = hit.get("payload") or {}

        print(
            f"rank={rank} "
            f"id={hit['id']} "
            f"score={hit['score']:.6f} "
            f"question={payload.get('question')} "
            f"answer_id={payload.get('answer_id')}"
        )

    if not hits:
        raise RuntimeError("qdrant returned no result")

    if int(hits[0]["id"]) != 1:
        raise RuntimeError(
            f"unexpected top result: {hits[0]}"
        )

    print()
    print("SEMANTIC_QDRANT_TEST_OK")
