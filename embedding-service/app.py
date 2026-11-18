import os
import time
import threading
from contextlib import asynccontextmanager
from typing import Literal

import torch
from fastapi import FastAPI, HTTPException, Request
from pydantic import BaseModel, Field
from sentence_transformers import SentenceTransformer


# 模型固定保存在项目目录，服务启动时只加载一次。
MODEL_PATH = os.getenv(
    "EMBEDDING_MODEL_PATH",
    "/home/lizibo/share/11.4-ai-chat/models/bge-small-zh-v1.5",
)

MODEL_NAME = "BAAI/bge-small-zh-v1.5"
VECTOR_DIMENSION = 512
MAX_BATCH_SIZE = 32
MAX_TEXT_BYTES = 8192

# BGE检索模型建议只给查询文本增加检索指令；
# 历史问题作为候选文档时保持原文。
QUERY_PREFIX = "为这个句子生成表示以用于检索相关文章："

# 当前虚拟机内存和CPU有限，只允许一个推理请求同时执行。
# 这样可以避免多个请求同时进入PyTorch导致内存和CPU瞬间升高。
MODEL_LOCK = threading.Lock()


class EmbedRequest(BaseModel):
    # 一次最多处理32条文本，避免单个请求占用过多内存。
    texts: list[str] = Field(min_length=1, max_length=MAX_BATCH_SIZE)

    # query表示当前待搜索的问题；document表示要建立索引的历史问题。
    type: Literal["query", "document"] = "document"


class EmbedResponse(BaseModel):
    model: str
    dimension: int
    count: int
    elapsed_ms: float
    vectors: list[list[float]]


@asynccontextmanager
async def lifespan(app: FastAPI):
    # 限制PyTorch CPU线程数，避免占满整个虚拟机。
    torch.set_num_threads(int(os.getenv("EMBEDDING_CPU_THREADS", "2")))

    print(f"[EMBEDDING] loading model from {MODEL_PATH}")

    model = SentenceTransformer(MODEL_PATH, device="cpu")

    # 启动阶段先做一次预热。
    # 如果模型损坏或维度错误，服务直接启动失败，而不是收到请求后才报错。
    warmup = model.encode(
        ["服务启动预热"],
        normalize_embeddings=True,
        convert_to_numpy=True,
        show_progress_bar=False,
    )

    if warmup.shape != (1, VECTOR_DIMENSION):
        raise RuntimeError(
            f"unexpected vector shape: {warmup.shape}, "
            f"expected=(1, {VECTOR_DIMENSION})"
        )

    app.state.model = model
    app.state.max_seq_length = model.max_seq_length

    print(
        f"[EMBEDDING] model ready: "
        f"name={MODEL_NAME} "
        f"dimension={VECTOR_DIMENSION} "
        f"max_seq_length={model.max_seq_length}"
    )

    yield

    # 服务退出后释放模型引用。
    app.state.model = None


app = FastAPI(
    title="AI Chat Embedding Service",
    version="1.0.0",
    lifespan=lifespan,
)


@app.get("/health")
def health(request: Request):
    return {
        "status": "ok",
        "model": MODEL_NAME,
        "dimension": VECTOR_DIMENSION,
        "max_seq_length": request.app.state.max_seq_length,
        "device": "cpu",
        "cpu_threads": torch.get_num_threads(),
    }


@app.post("/embed", response_model=EmbedResponse)
def embed(payload: EmbedRequest, request: Request):
    prepared_texts = []

    for index, text in enumerate(payload.texts):
        if not text.strip():
            raise HTTPException(
                status_code=400,
                detail=f"texts[{index}] cannot be empty",
            )

        text_bytes = len(text.encode("utf-8"))
        if text_bytes > MAX_TEXT_BYTES:
            raise HTTPException(
                status_code=400,
                detail=(
                    f"texts[{index}] is too large: "
                    f"{text_bytes} bytes, maximum={MAX_TEXT_BYTES}"
                ),
            )

        if payload.type == "query":
            prepared_texts.append(QUERY_PREFIX + text)
        else:
            prepared_texts.append(text)

    started = time.perf_counter()

    # 第一版串行执行模型推理，优先保证内存稳定和结果正确。
    with MODEL_LOCK:
        vectors = request.app.state.model.encode(
            prepared_texts,
            normalize_embeddings=True,
            convert_to_numpy=True,
            show_progress_bar=False,
        )

    elapsed_ms = (time.perf_counter() - started) * 1000.0

    if vectors.ndim != 2 or vectors.shape[1] != VECTOR_DIMENSION:
        raise HTTPException(
            status_code=500,
            detail=f"unexpected model output shape: {vectors.shape}",
        )

    return EmbedResponse(
        model=MODEL_NAME,
        dimension=VECTOR_DIMENSION,
        count=len(prepared_texts),
        elapsed_ms=round(elapsed_ms, 3),
        vectors=vectors.tolist(),
    )
