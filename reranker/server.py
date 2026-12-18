"""Cross-encoder reranker on ONNX Runtime (fastembed): no PyTorch, CPU only.

POST /rerank {"query": str, "documents": [str]} -> {"scores": [float]}
Scores are 0..1 (sigmoid of the model's logit), matching what the Go
service expects from a cross-encoder.
"""

import math
import os
from contextlib import asynccontextmanager

from fastapi import FastAPI, HTTPException
from fastembed.rerank.cross_encoder import TextCrossEncoder
from pydantic import BaseModel

MODEL_NAME = os.environ.get("RERANKER_MODEL", "jinaai/jina-reranker-v2-base-multilingual")
CACHE_DIR = os.environ.get("RERANKER_CACHE_DIR", "/models")
THREADS = int(os.environ.get("RERANKER_THREADS", "0")) or None  # None = all cores
BATCH_SIZE = int(os.environ.get("RERANKER_BATCH_SIZE", "16"))
# Passages arrive already cut to ~700 characters; this guards against callers
# that send whole documents, which would only cost time.
MAX_CHARS = int(os.environ.get("RERANKER_MAX_CHARS", "2000"))

_model: TextCrossEncoder | None = None


def get_model() -> TextCrossEncoder:
    global _model
    if _model is None:
        _model = TextCrossEncoder(model_name=MODEL_NAME, cache_dir=CACHE_DIR, threads=THREADS)
    return _model


def sigmoid(x: float) -> float:
    if x >= 0:
        return 1.0 / (1.0 + math.exp(-x))
    z = math.exp(x)
    return z / (1.0 + z)


@asynccontextmanager
async def lifespan(app):
    # Load (and on first start, download) the model before serving.
    get_model()
    yield


app = FastAPI(title="Cross-Encoder Reranker", lifespan=lifespan)


class RerankRequest(BaseModel):
    query: str
    documents: list[str]


@app.get("/health")
def health():
    return {"status": "ok", "model": MODEL_NAME, "runtime": "onnx"}


@app.get("/models")
def models():
    return {"supported": [m["model"] for m in TextCrossEncoder.list_supported_models()]}


@app.post("/rerank")
def rerank(request: RerankRequest):
    if not request.documents:
        return {"scores": []}
    docs = [d[:MAX_CHARS] for d in request.documents]
    try:
        logits = list(get_model().rerank(request.query, docs, batch_size=BATCH_SIZE))
    except Exception as exc:  # surface model errors as 500 with a short reason
        raise HTTPException(status_code=500, detail=f"rerank failed: {type(exc).__name__}") from exc
    return {"scores": [sigmoid(float(s)) for s in logits]}
