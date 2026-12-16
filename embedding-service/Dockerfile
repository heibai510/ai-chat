FROM python:3.10-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PIP_DEFAULT_TIMEOUT=600 \
    PIP_RETRIES=10

WORKDIR /app

COPY requirements.lock.txt ./requirements.lock.txt

# 只下载PyTorch本身，不在这个阶段处理networkx等间接依赖。
RUN python -m pip install \
      --no-cache-dir \
      --no-deps \
      --retries 10 \
      --timeout 600 \
      --index-url https://download.pytorch.org/whl/cpu \
      'torch==2.14.1+cpu'

# 其余依赖使用阿里云镜像，官方PyPI作为备用源。
RUN sed '/^torch==/d' requirements.lock.txt > requirements.no-torch.txt \
    && python -m pip install \
         --no-cache-dir \
         --retries 10 \
         --timeout 600 \
         --index-url https://mirrors.aliyun.com/pypi/simple/ \
         --extra-index-url https://pypi.org/simple \
         -r requirements.no-torch.txt \
    && rm -f requirements.no-torch.txt

RUN python -c "import fastapi, sentence_transformers, torch, uvicorn; print('torch =', torch.__version__)"

COPY app.py onnx_backbone.py export_onnx.py config.py config.yaml model.py scheduler.py metrics.py ./

CMD ["python", "-m", "uvicorn", "app:app", "--host", "127.0.0.1", "--port", "8000"]
