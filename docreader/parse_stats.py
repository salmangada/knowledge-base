"""How the current parse read its file, for the document's processing trace.

The server starts a record per request (begin), parsers fill in what they
know (record), and the server sends it back in ParseDone. Each gRPC request
runs in its own thread, so a context variable keeps parallel requests apart.
"""
import contextvars
from typing import Any, Dict

_current: contextvars.ContextVar = contextvars.ContextVar("parse_stats", default=None)


def begin() -> Dict[str, Any]:
    """Start the record of a new parse and return it."""
    stats: Dict[str, Any] = {}
    _current.set(stats)
    return stats


def record(**fields: Any) -> None:
    """Set fields of the current parse's record; without one, do nothing."""
    stats = _current.get()
    if stats is not None:
        stats.update(fields)
