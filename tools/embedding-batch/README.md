# 单并发批量编码基准

测试工具位于 ai-chat 的 tools/embedding-batch。仅测试已打包好的 HTTP 请求，不实现请求调度。输入格式为 {"texts":["文本一","文本二"]}。主机需要 Linux cgroup v2、Compose、curl、Python 3、Docker 镜像 quay.io/0voice/golang:1.20 和已部署的 ai-chat-local-embedding-service-1。参考版本 f286bdf，插桩依赖该版 app.py 以及 sentence-transformers 的 preprocess 与三个模型模块。

## 复算本次结果

在数据包解压目录运行 python3 report.py 即可重新生成 rounds.csv、summary.csv 和 tables.md，不访问服务器。每个 run/B*_R*.json 保留输入数组、按发送次序记录的请求 ID、耗时、错误和服务端原始 elapsed_ms。请求 i 从下标 i × batch 开始循环取样。run/stages.jsonl 是对应的单调时钟纳秒时间戳，CHECK 预检不纳入统计。脚本自动核对每批张量形状、全部请求与服务端记录的对应关系以及原始 elapsed_ms 与锁等待加编码计时的一致性。

## 重跑

在测试环境的 ai-chat 项目内放置本工具，确认原服务已健康启动。先把已有 run 及本轮统计文件独立存档，脚本会拒绝复用 run。重跑会短暂重启 Embedding 两次，期间可能影响访问。不要在有业务负载时运行。

```bash
cd tools/embedding-batch
bash run.sh >progress.log 2>&1 && python3 report.py
```

setup.sh 构建 Go 工具，profile.py 生成带计时的临时 app.py，使用只读挂载覆盖容器中的应用文件，原始源文件和镜像不变。run.sh 退出时自动调用 restore.sh。若进程被强制终止且未恢复，确认测试已停止后在本目录运行 bash restore.sh 并检查健康状态。旧容器日志仅存于该服务器 run/prior.log，不包含在结果包内。

## 指标定义

- bench.go 的参数依次为组名、并发（固定 1）、字数、请求数（0 代表按时间）、秒数、批量。CG 环境变量指向该容器的 cgroup 目录。每次 HTTP 返回后才发下一次，使用 Go 长连接客户端。每组 3 次预热，之后计时 15 秒，到期后等最后一个请求返回，计入总耗时。每轮重排组的先后顺序。
- 逐批核对返回数量、向量维度和每条向量平方和偏差不超过 0.001。错误请求不计入吞吐量。成功向量数除以实际持续秒数得到 vps，1000/vps 得到单向量摊销毫秒。客户端耗时含请求编码、传输、响应解析和校验。over3s 为客户端用时严格大于 3000 ms 的请求数，实际超时为 30 s。
- 服务端 dispatch 从 ASGI 入口到同步处理器，含读请求、JSON 解析、参数校验和调度。validate 是业务层检查。lock 是等待全局互斥锁。tokenize 为模型 preprocess。transformer、pool、normalize 是三个模块各自的 forward。other_encode 覆盖其他框架开销及 encode 内的额外归一化。encode 已包含这五项。build 是构造响应对象，serialize 是对象就绪至响应头发出前的框架处理，send 是 ASGI 发送与收尾。计时包装及逐批记录会有少量额外开销。
- CPU 是容器 cgroup CPU 时间与墙钟时间之比，双核上限约 200%。MiB 为容器 memory.current 每 100 ms 采样峰值，含 cgroup 计费的缓存，不能直接视为模型权重大小。全部请求由同机客户端发出，CPU 统计不含客户端。
- rounds.csv 中每行是一轮的一档，延迟单位 ms。summary.csv 中 requests、vectors、errors、over3s 按三轮相加，其他性能列按三轮分别取中位数，各列不保证严格相加。gain 按三轮向量吞吐中位数相对批量 1 计算。P50、P95、P99 用最近秩法，每批样本少时高分位接近最大值。
