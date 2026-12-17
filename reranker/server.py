import os
from contextlib import asynccontextmanager

from fastapi import FastAPI
from pydantic import BaseModel
from sentence_transformers import CrossEncoder

MODEL_NAME = os.environ.get(
    "RERANKER_MODEL", "cross-encoder/ms-marco-MiniLM-L-6-v2"
)
MAX_LENGTH = int(os.environ.get("RERANKER_MAX_LENGTH", "512"))

_model = None


def get_model() -> CrossEncoder:
    global _model
    if _model is None:
        _model = CrossEncoder(MODEL_NAME, max_length=MAX_LENGTH)
    return _model


@asynccontextmanager
async def lifespan(app):
    # Warm up the model at startup so the first request is fast.
    get_model()
    yield


app = FastAPI(title="Cross-Encoder Reranker", lifespan=lifespan)


class RerankRequest(BaseModel):
    query: str
    documents: list[str]


@app.get("/health")
def health():
    return {"status": "ok", "model": MODEL_NAME}


@app.post("/rerank")
def rerank(request: RerankRequest):
    model = get_model()
    pairs = [[request.query, doc] for doc in request.documents]
    scores = model.predict(pairs)
    if scores.ndim > 1 and scores.shape[-1] > 1:
        # Some cross-encoders return [batch, num_labels]; take the relevant class.
        scores = scores[:, -1]
    return {"scores": [float(score) for score in scores]}
