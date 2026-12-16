# BGE FP32 双后端

## 运行方式

当前项目的 sentence-transformers 6.3.0 与 transformers 5.20.2 保持不变。当前安装源可用的 optimum-onnx 版本要求 transformers 低于 4.58，改为在 SentenceTransformer 的首个模块中接入 OnnxBackbone。仅替换 BERT 的前向执行。分词、按长度分桶、张量补齐、CLS 池化和归一化仍走原来的路径，输入是三个 int64 张量，输出是 FP32 last_hidden_state。加载 ONNX 也需要保留原 BGE 目录，模型初始化时会先读取原模型并替换主干，不能只部署一份 ONNX 文件。

在 ai-chat 根目录构建含新依赖的服务镜像。首次部署先使用独立导出脚本。请确认原 BGE 目录存在，导出脚本遇到已存在的 model.onnx 会拒绝覆盖。

```bash
docker build --network host -t ai-chat/embedding-service:ort-candidate embedding-service
docker run --rm --network none \
  -v "$PWD/models/bge-small-zh-v1.5:/models/bge-small-zh-v1.5:ro" \
  -v "$PWD/models:/output" ai-chat/embedding-service:ort-candidate python export_onnx.py
```

导出使用 PyTorch TorchScript 路径与 opset 18，动态 batch 和 sequence 轴。每次原始权重变更后要单独导出配套 ONNX，验证后一起发布。原文件及新生成的 models/bge-small-zh-v1.5-onnx/model.onnx 均不进入 Git。导出一次即可，服务只读加载。

修改 embedding-service/config.yaml 的 model.backend 为 torch 或 onnx，模型的共同路径使用 path，ONNX 图所在目录使用 onnx_path。已安装双后端镜像时，修改设置后到 ai-chat-stack 中运行以下命令。该操作会短暂重建 Embedding 服务。

```bash
docker compose up -d --no-build --no-deps --force-recreate --wait embedding-service
curl -fsS http://127.0.0.1:8000/health
```

## 复现实验

在 ai-chat 根目录执行。需要预先准备 CPU 版服务镜像和两种模型。容器使用 host 网络并且仅监听回环地址。工具依赖 Linux cgroup v2、Docker、本地 Go 构建镜像 quay.io/0voice/golang:1.20 和 Python 3.10+。请先确认临时端口空闲、旧结果已单独归档。

```bash
set -e
export id=embed-comparison
dir="$(mktemp -d)"
for b in torch onnx; do
  sed "s/^  backend: .*/  backend: $b/" embedding-service/config.yaml > "$dir/$b.yaml"
  port=18080
  if [ "$b" = torch ]; then port=18081; fi
  docker run -d --network host --name "$id-$b" -v "$PWD/models:/models:ro" \
    -v "$dir/$b.yaml:/app/config.yaml:ro" ai-chat/embedding-service:ort-candidate \
    python -m uvicorn app:app --host 127.0.0.1 --port "$port"
done
# 等两个服务的 /health 均返回 ok
REFERENCE_PORT=18081 TEST_PORT=18080 python3 embedding-service/tests/test_embedding.py
cd tools/embedding-onnx
python3 verify.py
bash run.sh >progress.log 2>&1
python3 report.py
docker stop "$id-onnx" "$id-torch"
docker rm "$id-onnx" "$id-torch"
```

单独复算压测结果只需解压后在 tools/embedding-onnx 执行 python3 report.py。两服务采用相同 CPU 线程数 2 和原有 4/2/1 分桶轮询，各档交替更换先测的后端，两个服务不同时加压。每档 4 次串行预热，随后闭环发压 15 秒并计入最后的响应时间，每次请求一条文本。固定组为原 30 字语料，混合组每 30 条按短中长 21/6/3 循环。端到端计时包含 JSON 处理和客户端向量验证。P50、P95、P99 采用最近秩，只统计成功响应。

summary.csv 中 kind 30 是固定 30 字，0 是混合，deadline 是混合 3 秒实际客户端超时。普通组客户端最多等待 30 秒。over3s 是观测到耗时大于 3 秒的全部请求数，业务复测请以 errors 和 ok 为准。qps 为成功数除以整组墙钟秒数，within3s_qps 为 3 秒内成功数除以同一时长。CPU 为容器 cgroup CPU 时间与墙钟时间比，单核 100%。内存取容器 memory.current 每 200 ms 采样峰值，包含缓存。prepare_ms 是单条分词，wait_ms 是单条排队，model_batch_ms 是整批模型执行含池化，post_batch_ms 是整批最终归一化及转 Python 列表，worker_batch_ms 还包括补齐和线程调度。发生断连时分词也含后来取消的任务，分母为实际开始编码的条数。完整记录在 run 目录。

离线检索对比使用确定性余弦精排，测试 30 个查询、24 个文档，严格以大于 0.7 判断命中。分别核对 ONNX 查询与旧文档向量、ONNX 查询与重算文档向量。不写实际 KVStore，也不代表 HNSW 近似检索的线上召回率。
