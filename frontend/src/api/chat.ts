import api from "./client";
import type {
  Session,
  Message,
  ChatRequest,
  SSEEvent,
  ReferenceItem,
} from "../types";

// Sessions
export const createSession = (title: string, knowledgeBaseId?: string) =>
  api.post<Session>("/sessions", { title, knowledge_base_id: knowledgeBaseId });

export const listSessions = () => api.get<Session[]>("/sessions");

export const updateSession = (id: string, title: string) =>
  api.put<Session>(`/sessions/${id}`, { title });

export const deleteSession = (id: string) => api.delete(`/sessions/${id}`);

export const getSessionMessages = (id: string, limit = 100) =>
  api.get<{ messages: Message[] }>(`/sessions/${id}/messages`, {
    params: { limit },
  });

// Chat with SSE streaming
export const streamChat = (
  sessionId: string,
  request: ChatRequest,
  cb: {
    onStream: (content: string) => void;
    onReferences: (refs: { references?: ReferenceItem[] }) => void;
    onThinking?: (label: string) => void;
    onComplete: () => void;
    onError: (error: string) => void;
  },
): AbortController => {
  const controller = new AbortController();
  const token = localStorage.getItem("token");
  // complete/error must fire exactly once, however the stream ends.
  let finished = false;
  const callbacks = {
    ...cb,
    onComplete: () => {
      if (finished) return;
      finished = true;
      cb.onComplete();
    },
    onError: (error: string) => {
      if (finished) return;
      finished = true;
      cb.onError(error);
    },
  };

  fetch(`/api/v1/chat/${sessionId}`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify(request),
    signal: controller.signal,
  })
    .then(async (response) => {
      if (!response.ok) {
        const error = await response.json().catch(() => ({}));
        callbacks.onError(
          error.error || `Chat request failed (${response.status})`,
        );
        return;
      }

      const reader = response.body?.getReader();
      if (!reader) {
        callbacks.onError("No response body");
        return;
      }

      const decoder = new TextDecoder();
      let buffer = "";

      while (true) {
        const { done, value } = await reader.read();
        if (done) break;

        buffer += decoder.decode(value, { stream: true });
        const lines = buffer.split("\n");
        buffer = lines.pop() || "";

        for (const line of lines) {
          if (line.startsWith("data: ")) {
            try {
              const event: SSEEvent = JSON.parse(line.slice(6));
              switch (event.type) {
                case "stream":
                  callbacks.onStream(event.data.content || "");
                  break;
                case "references":
                  callbacks.onReferences(event.data);
                  break;
                case "thinking":
                  callbacks.onThinking?.(event.data.content || "");
                  break;
                case "complete":
                  callbacks.onComplete();
                  break;
                case "error":
                  callbacks.onError(event.data.message || "Unknown error");
                  break;
              }
            } catch {
              // Skip malformed events
            }
          }
        }
      }

      callbacks.onComplete();
    })
    .catch((err) => {
      if (err.name !== "AbortError") {
        callbacks.onError(err.message);
      }
    });

  return controller;
};
