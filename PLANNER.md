# Planner

The planner reads a message **before** anything is searched. It turns what the user typed into a question that search can find, and decides how to answer it. It is one model call.

## Example

The user asks *"What is Kafka retention?"* and gets an answer from `Kafka.pdf`. Then they type:

> how do I change it?

No document says what "it" is, so searching for these words finds little. The planner sees the conversation and replies:

```json
{"operation": "lookup", "query": "How do I change Kafka retention?"}
```

The app searches for the new query instead.

## What it does with a message

After the same first question:

| The user types | Kind | What happens |
|---|---|---|
| how do I change it? | `lookup` | Searches "How do I change Kafka retention?" |
| how do I change it, and what is the MFA policy? | `lookup` | Searches each question on its own |
| summarize it | `summarize` | Reads `Kafka.pdf`, no search |
| compare it with the redis notes | `compare` | Reads `Kafka.pdf` and `Redis.md` |
| make it shorter | `conversation` | Rewrites the last answer, no search |
| fggshggdhgdfgd | `unclear` | Asks the user to say it in other words, unless a document has that text |

With no earlier question, "summarize the doc" becomes `clarify`: the app asks which document is meant.

## The app checks the planner

A new query must keep at least one of the user's own words, unless the message only points back ("why?", "tell me more"). If "who salman" comes back as "What is Kafka retention?", the app drops that and searches for "who salman".

## When it runs

- **Follow-ups:** always, except small talk like "thanks" and bare signs like "??".
- **First questions:** only for summaries, comparisons or several questions at once. Others go straight to search.
- **If it fails:** the message is treated as a `lookup`.

Code: `internal/service/planner.go`; the kinds are listed in `chat_kinds.go`.
