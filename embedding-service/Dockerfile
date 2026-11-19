FROM python:3.10-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1

WORKDIR /app

COPY requirements.lock.txt ./requirements.lock.txt

# 本地Compose复用项目已经验证过的CPU依赖，避免每次构建重复下载PyTorch。
COPY .venv/lib/python3.10/site-packages/ /usr/local/lib/python3.10/site-packages/

RUN python -c "import fastapi, sentence_transformers, torch, uvicorn; print(torch.__version__)"

COPY app.py ./app.py

CMD ["python", "-m", "uvicorn", "app:app", "--host", "127.0.0.1", "--port", "8000"]
