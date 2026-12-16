import asyncio
from contextlib import asynccontextmanager
from time import perf_counter

from fastapi import FastAPI, HTTPException, Request
from pydantic import BaseModel, ConfigDict, Field

from config import load_config
from model import DIMENSION, MODEL_NAME, Encoder
from scheduler import Scheduler

config = load_config()


class EmbedRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")
    texts: list[str] = Field(min_length=1, max_length=config.request.max_texts_per_request)


class EmbedResponse(BaseModel):
    model: str
    dimension: int
    count: int
    elapsed_ms: float
    vectors: list[list[float]]


@asynccontextmanager
async def lifespan(app: FastAPI):
    encoder = Encoder(config.model)
    enabled = config.batching.enabled
    warmup = (encoder.forward([encoder.prepare("服务启动预热")]) if enabled
              else encoder.original(["服务启动预热"]))
    if len(warmup) != 1 or len(warmup[0]) != DIMENSION:
        raise RuntimeError("模型预热失败")
    app.state.encoder = encoder
    app.state.lock = asyncio.Lock()
    app.state.scheduler = Scheduler(config.batching, encoder) if enabled else None
    try:
        yield
    finally:
        if app.state.scheduler:
            await app.state.scheduler.close()


app = FastAPI(title="AI Chat Embedding Service", version="1.1.0", lifespan=lifespan)


@app.get("/health")
async def health():
    scheduler = app.state.scheduler
    if scheduler and scheduler.worker.done():
        raise HTTPException(503, "调度器不可用")
    return dict(status="ok", model=MODEL_NAME, dimension=DIMENSION,
                max_seq_length=app.state.encoder.model.max_seq_length,
                device=config.model.device, cpu_threads=config.model.cpu_threads,
                backend=config.model.backend, batching_enabled=scheduler is not None)


@app.get("/batch-stats")
async def stats():
    scheduler = app.state.scheduler
    return scheduler.snapshot() if scheduler else {"buckets": {}}


async def disconnected(request):
    # FastAPI 已读完请求体。连接关闭时取消尚未出队的任务。
    while True:
        if (await request.receive())["type"] == "http.disconnect":
            return


async def scheduled(request, texts):
    try:
        futures = app.state.scheduler.submit(texts)
    except asyncio.QueueFull:
        raise HTTPException(503, "Embedding 队列已满")
    result = asyncio.gather(*futures)
    watcher = asyncio.create_task(disconnected(request))
    try:
        await asyncio.wait((result, watcher), return_when=asyncio.FIRST_COMPLETED)
        if not result.done():
            raise HTTPException(499, "客户端已断开")
        return result.result()  # gather 按原始请求顺序返回
    finally:
        watcher.cancel()
        for future in futures:
            if not future.done():
                future.cancel()
        await asyncio.gather(watcher, result, return_exceptions=True)


@app.post("/embed", response_model=EmbedResponse)
async def embed(payload: EmbedRequest, request: Request):
    for index, text in enumerate(payload.texts):
        if not text.strip():
            raise HTTPException(400, f"texts[{index}] cannot be empty")
        if len(text.encode("utf-8")) > config.request.max_text_bytes:
            raise HTTPException(400, f"texts[{index}] is too large")
    start = perf_counter()
    if app.state.scheduler:
        vectors = await scheduled(request, payload.texts)
    else:
        async with app.state.lock:
            vectors = await asyncio.to_thread(app.state.encoder.original, payload.texts)
    if len(vectors) != len(payload.texts) or any(len(v) != DIMENSION for v in vectors):
        raise HTTPException(500, "模型输出维度错误")
    return EmbedResponse(model=MODEL_NAME, dimension=DIMENSION, count=len(vectors),
                         elapsed_ms=round((perf_counter() - start) * 1000, 3), vectors=vectors)
