# Graph

Graph reads files such as resumes, papers and company documents, and shows the people, companies and topics in them, how they connect, and the sentence each connection was read in. It is its own section beside Documents and Chat. [ARCHITECTURE.md](ARCHITECTURE.md) covers the rest of the app.

- [Run it](#run-it)
- [How a file is read](#how-a-file-is-read)
- [When two names are one thing](#when-two-names-are-one-thing)
- [A candidate's profile](#a-candidates-profile)
- [Search](#search)
- [What is stored where](#what-is-stored-where)
- [The code](#the-code)
- [Extend it](#extend-it)
- [Settings and commands](#settings-and-commands)

## Run it

```bash
make dev-infra      # Postgres, Qdrant, Neo4j, MinIO, DocReader
make run            # backend on http://localhost:8080
make frontend-dev   # frontend on http://localhost:5173
```

Set `NEO4J_ENABLE=true` in `.env`. Then open **http://localhost:5173/graph**, create a section and add files. Reading files needs an embedding key and a model key (Settings).

The log says `Graph database connected` when Neo4j is in use. Look inside it at http://localhost:7474. Without Neo4j, everything but Search works; files wait and are copied once it is there.

**First start after the update:** migration 22 makes resume knowledge bases general ones and deletes the saved resume profiles. The documents stay. To see resumes as people again, add the files to a Graph section.

With the full Docker stack: `NEO4J_ENABLE=true docker compose --profile neo4j up -d --build`.

## How a file is read

Files use the same queue as other documents, with two steps of their own:

```
parse ─▶ embed ─▶ extract ─▶ connect ─▶ ready
                    │            │
                    │            └ match each name to a known thing, save in one transaction
                    └ a model lists things and connections, and the line that shows each one
```

- **Extract** reads about 3,000 tokens per model call, up to 4 calls at once. The model gives the number of the line that shows a connection, and the quote is copied from that line, never written by the model. Whatever the text does not prove is dropped: a name that is not in the file, a line about something else, a year that is not there.
- **Dates** are kept as written. The model also gives their start and end ("2020-01", "present"), so any language and format works.
- **A retry** pays only for the parts that are missing (`graph_windows`).
- **Long files** pause first and show how many calls they need (`graph.confirm_calls`).

## When two names are one thing

| Case | What happens |
|---|---|
| Same email, phone, web address or DOI, and the names fit | Joined |
| Same email or web address, but different names | You are asked |
| Same company, topic or place name after cleaning ("Acme Pvt. Ltd." = "ACME"), or a known other name | Joined |
| Similar names, or names that differ in brackets, "(Delhi)" and "(Bombay)" | The model decides; you can undo it |
| Two people with the same name | Never joined by name alone; you are asked |
| Projects with the same title | One project for the same person, two for two people. You are not asked |
| You merge them: **Merge duplicates** in a list, or **Merge** on a page ("AWS" and "Amazon Web Services") | Joined under the name you pick. Later files with any of these names join it too |

Every join can be undone, a file can be separated, and your answers and corrections survive reading the file again. Sections of one user share things unless a section is kept separate.

## A candidate's profile

Each resume of one person is a version: v1, v2, and **All** together. The resume with the latest dates in it is the newest, also when an older one is added later. A version shows what is new, what it leaves out and where its dates differ from another one. Overlapping jobs count once in the total time.

The layout is the `profile` block of the template (`config/graph_templates/resume.yaml`): which connections, in which order, as `timeline`, `cards` or `chips`. Sections made before a template gained a type (projects) can add it in **Settings**, then read their files again.

## Search

The **Search** tab of a section answers questions such as "Java developers with Kafka and AWS", with the sentence that proves each match.

```
question ─▶ form ─▶ known things ─▶ fixed Neo4j query ─▶ proof from Postgres ─▶ ranked
            │       │
            │       └ "AWS" → Amazon Web Services: other names, abbreviations, parts of names, typos
            └ one short model call; you see the form as filters and can change them without a model
```

| Question | Form |
|---|---|
| Java developers with Kafka | `find`: things of a type with these connections, ranked by how many fit |
| Who worked with Asha at the same time? Which candidates worked together, and for how long? | `together`: the same thing at the other end, in overlapping periods, with how long. Without a name: every pair |
| Who works on similar topics? | `similar`: what is shared counts more when few have it |
| How are Asha and Ben connected? | `path`: up to 3 ways of at most 4 steps |
| What do my sections have in common? | `shared` |

- The model never writes a query. A name that is not in the question is dropped, and a known name that the model skipped is added.
- A name that nothing in the section has is looked for in the text of the files, and shown as "mentions".
- Parts of the question that no filter covers ("5 years") are shown as not used. They only affect the order, through the search used for documents.
- An older file's "Present" does not count once another file gives the end.
- Without a model key, the known names in the question become the filters.

## What is stored where

| Store | Holds |
|---|---|
| **Postgres** | Everything. It is the truth |
| **Neo4j** | A copy of the connections, for following them. `make graph-rebuild` fills it again |
| **Qdrant** | Vectors of the text, as for other documents |
| **MinIO or disk** | The uploaded files |

| Postgres table | Holds |
|---|---|
| `graph_sections` | A section's types and settings |
| `graph_documents`, `graph_windows` | The state of each file; the model's answers so far |
| `graph_mentions`, `graph_facts` | What one file says: the names in it, and the connections with their sentence |
| `graph_entities`, `graph_entity_keys` | The real things, and what identifies them |
| `graph_match_reviews`, `graph_corrections` | "Same or different?" questions and joins; connections you marked right or wrong |

## The code

Read `internal/graph` in this order:

| File | Does |
|---|---|
| `schema.go` | What a section looks for: types, connections, templates |
| `extract.go`, `check.go` | Asks the model; keeps only what the text proves |
| `names.go`, `match.go`, `similar.go` | Cleans names; decides what is the same |
| `save.go`, `reviews.go` | Saves a file; join, undo, separate, correct |
| `read.go`, `access.go` | The pages; which sections a user may see |
| `profile.go` | The profile page: its layout from the template, the versions |
| `question.go`, `link.go`, `search.go` | Search: the question as a form, its names as known things, the answer with proof |
| `index.go`, `neo4j_index.go`, `neo4j_search.go`, `sync.go` | The graph database: what it must do, the Neo4j queries, keeping it up to date |
| `process.go` | Ties the steps together for the queue |

Around it: `internal/graphdb` (the Neo4j connection, reusable), `internal/service/graph_stage.go` (the queue's steps), `internal/handler/graph.go` (HTTP), `frontend/src/views/Graph*.vue` and `frontend/src/components/graph`.

## Extend it

| To add | Do |
|---|---|
| A new kind of section (contracts, products…) | A YAML file in `config/graph_templates`. No code |
| A profile page for what its files are about | A `profile` block in that YAML file. No code |
| Other names for the same thing ("K8s") | `aliases` of the type in that YAML file |
| A rule for types that are titles, such as projects | `titled: true` on the type: a name inside a sentence is not one |
| Details that are connections too | `lists` on the connection: a project's technologies are also skills |
| Another graph database | Implement `graph.Index` (4 methods), and `graph.Finder` (4) for Search, and pass it to `graph.NewSyncer` |
| Another feature on Neo4j | Use `internal/graphdb`; keep the queries in the feature |

## Settings and commands

| Setting | Meaning | Default |
|---|---|---|
| `NEO4J_ENABLE`, `NEO4J_URI`, `NEO4J_USERNAME`, `NEO4J_PASSWORD` | The Neo4j server | off, `bolt://localhost:7687` |
| `MAX_DOCS_PER_SECTION` | Files in one section (0 = no limit) | 1000 |
| `graph.confirm_calls` in `config/config.yaml` | Ask before a file that needs more model calls | 40 |

```bash
make graph-rebuild                     # fill Neo4j again from Postgres, no model calls
go run ./cmd/grapheval -dry-run        # calls and cost of the accuracy check
go run ./cmd/grapheval                 # accuracy on made-up files (calls the model, about 1.5 cents)
go run ./cmd/grapheval -questions      # how search questions are understood (about half a cent)
```

**Accuracy** with gpt-4o-mini on 39 made-up files (24 resumes, 10 papers, 5 company texts), 2027-01-02: 97% of the connections kept are right and 95% of the expected ones are found. Resumes: 99% and 99%; papers: 91% and 86%. The target is 90% right and 80% found. Answers vary by a few points between runs. Of the first 24 search questions, 18 to 20 became the expected form, before later changes to the prompt and the checks in code. Run both again after changing a prompt, a template or the model.
