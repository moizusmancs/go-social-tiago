# social — architecture, schema & backend behavior reference

Go REST API (`chi` router), PostgreSQL persistence, optional Redis cache, JWT auth, Mailtrap/SendGrid email. This document traces **every layer, every function, and the exact runtime behavior** — including a few real bugs found by following the code path by hand rather than assuming intent. It also carries the full database schema and a complete architecture diagram, so this one file is the single reference for how the system is built and how it actually behaves.

---

## 1. Architecture — layers and the complete request-flow diagram

```
cmd/api/*.go            HTTP layer: routing, middleware, request/response, validation
  ├─ internal/auth       JWT issuing + verification (interface + impl)
  ├─ internal/mailer     Email sending (interface + Mailtrap/SendGrid impls + templates)
  ├─ internal/ratelimiter  Per-IP fixed-window limiter (interface + impl)
  ├─ internal/store       Persistence layer (interface + Postgres impl) — the "model" layer
  │    └─ cache           Redis read-through cache, currently only for Users
  ├─ internal/db          *sql.DB constructor (pool config, ping)
  └─ internal/env         os.Getenv wrappers with typed fallbacks
```

Nothing here is a classic "controller/service/repository" split — `cmd/api` handlers talk **directly** to `store.Storage` (no separate service layer). The `store` package is the only thing that knows SQL; everything above it works with Go structs and `store.Err*` sentinel errors.

Dependency injection is manual: `main.go` constructs every concrete implementation (`db.New`, `cache.NewRedisStorage`, `auth.NewJWTAuthenticator`, `mailer.NewMailTrapClient`, `ratelimiter.NewFixedWindowLimiter`, `store.NewStorage`) and wires them into a single `application` struct (`cmd/api/api.go:29`) that every HTTP handler is a method on. That's the whole DI container.

### The complete request-flow diagram

```mermaid
flowchart TD
    Client(["HTTP client"])

    subgraph MW["Global middleware — every request, in order"]
        direction LR
        M1["RequestID"] --> M2["RealIP"] --> M3["Logger"] --> M4["Recoverer"] --> M5["CORS"] --> M6["RateLimiterMiddleware*"] --> M7["Timeout 60s"]
    end

    Client --> MW --> Router{{"chi router — /v1"}}

    Router -->|public| Public["Public handlers<br/>health, swagger,<br/>register, login, activate"]
    Router -->|protected| AuthMW["AuthTokenMiddleware<br/>verify JWT → load user"]

    AuthMW --> PostMW["postsContextMiddleware<br/>(/posts/{postID} routes only)"]
    PostMW --> Own["checkPostOwnership<br/>(PATCH/DELETE only)"]

    Public --> Handlers["Handlers — business layer<br/>auth.go / users.go / posts.go / feed.go / health.go"]
    AuthMW -->|routes with no post context| Handlers
    Own --> Handlers

    Handlers --> JWT[["internal/auth<br/>JWTAuthenticator"]]
    Handlers --> Mailer[["internal/mailer<br/>mailtrapClient"]]
    Handlers --> Store["internal/store.Storage<br/>Users · Posts · Comments · Followers · Roles"]
    Handlers --> Cache["cache-aside getUser()"]

    Cache -.->|hit| Redis[("Redis<br/>60s TTL")]
    Cache -.->|miss, then populate| Store
    Store --> PG[("PostgreSQL")]
    Mailer --> SMTP[["Mailtrap<br/>live / sandbox SMTP"]]
    M6 -.->|backed by| RL[["internal/ratelimiter<br/>20 req / 5s per IP"]]
```

Reading it top to bottom: every request passes through the same seven global middlewares in the order chi registers them (§3 has the exact behavior of each). The router then splits into public routes (no auth) and protected routes, which all pass through `AuthTokenMiddleware` first; only the two post-mutation routes (`PATCH`/`DELETE /posts/{postID}`) additionally layer `postsContextMiddleware` then `checkPostOwnership` before reaching a handler. From there, every handler talks to the same four things: the JWT authenticator (to mint tokens on login), the mailer (only on registration), the store interface (the only thing that touches SQL), and — for user lookups specifically — a cache-aside helper that checks Redis before falling back to Postgres and populating the cache on a miss. The rate limiter sits off to the side of the middleware chain, consulted by one of the seven global middlewares rather than being a layer requests pass "through."

---

## 2. Database schema

Six tables, built up across 13 migrations in `cmd/migrate/migrations/`.

```mermaid
erDiagram
    ROLES ||--o{ USERS : "role_id"
    USERS ||--o{ POSTS : "user_id (author)"
    USERS ||--o{ COMMENTS : "user_id (author)"
    POSTS ||--o{ COMMENTS : "post_id"
    USERS ||--o{ USER_INVITATIONS : "user_id"
    USERS ||--o{ FOLLOWERS : "user_id = the follower"
    USERS ||--o{ FOLLOWERS : "follower_id = the followee"

    ROLES {
        bigint id PK
        varchar name UK
        int level
        text description
    }
    USERS {
        bigint id PK
        varchar username UK
        citext email UK
        bytea password
        timestamptz created_at
        boolean is_active
        int role_id FK
    }
    POSTS {
        bigint id PK
        text title
        bigint user_id FK
        text content
        text_array tags
        timestamptz created_at
        timestamptz updated_at
        int version
    }
    COMMENTS {
        bigint id PK
        bigint post_id FK
        bigint user_id FK
        text content
        timestamptz created_at
    }
    USER_INVITATIONS {
        bytea token PK
        bigint user_id FK
        timestamptz expiry
    }
    FOLLOWERS {
        bigint user_id PK
        bigint follower_id PK
        timestamptz created_at
    }
```

`tags` is a native Postgres `text[]` (shown above as `text_array` since ER attribute types can't contain brackets). `followers` has no surrogate id — its primary key is the `(user_id, follower_id)` pair, and both columns cascade on delete.

### Relationships

| From | Column | References | Meaning |
|---|---|---|---|
| `users` | `role_id` | `roles.id` | every user has exactly one role |
| `posts` | `user_id` | `users.id` | author of the post |
| `comments` | `post_id` | `posts.id` | comment belongs to a post |
| `comments` | `user_id` | `users.id` | author of the comment |
| `user_invitations` | `user_id` | `users.id` | pending signup invite for a user |
| `followers` | `user_id` | `users.id` | **the follower** — who performed the follow (the actor) |
| `followers` | `follower_id` | `users.id` | **the followee** — who is being followed (the target) |

> **Correction from the earlier standalone ER diagram:** an initial version of this schema doc (published separately before the code was traced function-by-function) assumed the more English-reads-naturally mapping — `user_id` = "the user being followed," `follower_id` = "the user doing the following." Tracing `FollowerStore.Follow`'s actual `INSERT` against how `GetUserFeed` reads the table (§10) shows the opposite is true: `user_id` is the actor, `follower_id` is the target. The table above reflects the real, traced semantics, not the column names' plain-English reading.

### Indexes

| Index | Definition | Purpose |
|---|---|---|
| `idx_comments_content` | GIN trigram on `comments.content` | fast `ILIKE`/text search |
| `idx_posts_title` | GIN trigram on `posts.title` | fast `ILIKE`/text search |
| `idx_posts_tags` | GIN on `posts.tags` | array-containment (`@>`) queries |
| `idx_users_username` | B-tree on `users.username` | lookups/sorting by username |
| `idx_posts_user_id` | B-tree on `posts.user_id` | feed/author queries |
| `idx_comments_post_id` | B-tree on `comments.post_id` | fetching a post's comments |

Also worth knowing: `users.email`, `users.username`, and `roles.name` all carry `UNIQUE` constraints (that's what `UserStore.Create`'s `ErrDuplicateEmail`/`ErrDuplicateUsername` mapping in §8 depends on).

---

## 3. Request lifecycle (middleware chain)

Defined in `mount()`, [api.go:96](cmd/api/api.go#L96). Chi middlewares run in registration order, wrapping outward-in:

1. **`middleware.RequestID`** — stamps a request ID into context (used by `middleware.Logger`).
2. **`middleware.RealIP`** — rewrites `r.RemoteAddr` from `X-Forwarded-For`/`X-Real-IP` if present. This matters because the rate limiter keys off `r.RemoteAddr` later.
3. **`middleware.Logger`** — logs method/path/status/latency per request.
4. **`middleware.Recoverer`** — catches panics in any handler, converts to a 500 instead of crashing the process.
5. **`cors.Handler`** — allows only `CORS_ALLOWED_ORIGIN` (default `http://localhost:5174`), methods GET/POST/PUT/DELETE/OPTIONS, `AllowCredentials: false`.
6. **`app.RateLimiterMiddleware`** (conditionally, if `RATE_LIMITER_ENABLED`) — see §6.
7. **`middleware.Timeout(60s)`** — cancels the request context after 60s.

Then under `/v1`, routes branch into public and protected groups (see route tree in §4). Two **route-scoped** middlewares layer on top of this global chain:

- **`app.AuthTokenMiddleware`** — applied to `/posts`, `/users/{userID}/*`, `/users/feed`. Requires a valid JWT.
- **`app.postsContextMiddleware`** — applied to `/posts/{postID}/*`. Loads the post once and stashes it in context so `getPostHandler`/`updatePostHandler`/`deletePostHandler`/`checkPostOwnership` don't each re-query it.
- **`app.checkPostOwnership(role, handler)`** — not chi middleware, just a handler-wrapping function, applied individually to PATCH and DELETE on a post.

---

## 4. Route tree (exact)

From [api.go:121-163](cmd/api/api.go#L121):

| Method | Path | Middleware | Handler |
|---|---|---|---|
| GET | `/v1/health` | — | `healthCheckHandler` |
| GET | `/v1/debug/vars` | `BasicAuthMiddleware` | Go's built-in `expvar` handler |
| GET | `/v1/swagger/*` | — | swagger UI (serves `docs/docs.go`) |
| POST | `/v1/posts` | `AuthTokenMiddleware` | `createPostHandler` |
| GET | `/v1/posts/{postID}` | `AuthTokenMiddleware`, `postsContextMiddleware` | `getPostHandler` |
| PATCH | `/v1/posts/{postID}` | `AuthTokenMiddleware`, `postsContextMiddleware`, `checkPostOwnership("moderator", …)` | `updatePostHandler` |
| DELETE | `/v1/posts/{postID}` | `AuthTokenMiddleware`, `postsContextMiddleware`, `checkPostOwnership("admin", …)` | `deletePostHandler` |
| PUT | `/v1/users/activate/{token}` | — (public) | `activateUserHandler` |
| GET | `/v1/users/{userID}` | `AuthTokenMiddleware` | `getUserHandler` |
| PUT | `/v1/users/{userID}/follow` | `AuthTokenMiddleware` | `followUserHandler` |
| PUT | `/v1/users/{userID}/unfollow` | `AuthTokenMiddleware` | `unfollowUserHandler` |
| GET | `/v1/users/feed` | `AuthTokenMiddleware` | `getUserFeedHandler` |
| POST | `/v1/authentication/user` | — (public) | `registerUserHandler` |
| POST | `/v1/authentication/token` | — (public) | `createTokenHandler` |

Notable: **`GET /posts/{postID}` has no ownership/role check** — any authenticated user can read any post. Only mutation (PATCH/DELETE) is gated by ownership-or-role. This models an open social feed, not a private-document system.

---

## 5. `cmd/api` — the HTTP layer, function by function

### `main.go`
`main()` builds a `config` struct entirely from `env.Get*` calls (all with hardcoded dev-friendly fallbacks — flagged in the quirks summary and fixed in §16.8), then in order:
1. Creates the zap production logger (JSON structured logs to stdout).
2. Opens the Postgres pool via `db.New` and pings it — **fatal exit if the DB is unreachable at boot**.
3. If `REDIS_ENABLED`, connects a Redis client (no ping — connection is lazy, first command will surface errors).
4. Builds the fixed-window rate limiter.
5. Builds the Mailtrap mail client (`mailer.NewMailTrapClient`) — **fatal exit if `MAILTRAP_API_KEY` is empty**. The SendGrid client is constructed too but commented out/unused (`mailer := mailer.NewSendgrid(...)` is dead-commented) — Mailtrap is the active mailer.
6. Builds the JWT authenticator.
7. Wraps `store.NewStorage(db)` and `cache.NewRedisStorage(rdb)`.
8. Registers three `expvar` metrics: static `version` string, live DB pool stats (`db.Stats()`), live goroutine count — all readable at `/v1/debug/vars` behind Basic Auth.
9. Calls `app.mount()` to build the router, then `app.run(mux)` to serve.

`run()` starts `http.Server` with `WriteTimeout: 30s, ReadTimeout: 10s, IdleTimeout: 1m`, and implements **graceful shutdown**: a goroutine listens for `SIGINT`/`SIGTERM`, and on signal calls `srv.Shutdown(ctx)` with a 5s deadline, letting in-flight requests finish (or be cut off after 5s) instead of dropping connections immediately.

### `middleware.go`

- **`AuthTokenMiddleware(next)`** — [middleware.go:15](cmd/api/middleware.go#L15). Reads `Authorization: Bearer <token>`, 401s if missing or malformed. Validates the JWT via `app.authenticator.ValidateToken`. Extracts `claims["sub"]` — note this is a `float64` because Go's default JSON decoding turns all numbers into `float64`, so the code does `strconv.ParseInt(fmt.Sprintf("%.f", claims["sub"]), 10, 64)` to round-trip it back to an int64 user ID (a common but slightly fragile JWT-in-Go pattern). Calls `app.getUser(ctx, userID)` (cache-or-DB, see below) and stashes the `*store.User` in context under `userCtx`. **If the user's DB row has `is_active = false`, `getUser` returns `ErrNotFound` and the request is 401'd** — so an unconfirmed account cannot authenticate anywhere, even with a technically-valid signed token.

- **`BasicAuthMiddleware()`** — [middleware.go:57](cmd/api/middleware.go#L57). Returns a middleware-constructing closure (used as `app.BasicAuthMiddleware()`, called once to get the actual middleware). Decodes `Authorization: Basic <base64(user:pass)>` and compares against `AUTH_BASIC_USER`/`AUTH_BASIC_PASS` (default `admin`/`admin`). Only guards `/debug/vars`.

- **`checkPostOwnership(requiredRole, next)`** — [middleware.go:96](cmd/api/middleware.go#L96). Pulls user and post out of context (both already loaded by earlier middleware). If `post.UserID == user.ID`, always allow — **owners bypass role checks entirely**. Otherwise calls `checkRolePrecedence` to see if the requester's role level is high enough: on a lookup error it 500s (`internalServerError`), on an insufficient level it 403s via **`forbiddenResponse`** (errors.go — logs a `Warn` and writes `{"error":"forbidden"}`), and only if allowed does it call `next`.

- **`checkRolePrecedence(ctx, user, roleName)`** — looks up the *required* role row by name (`app.store.Roles.GetByName`) and compares `user.Role.Level >= role.Level`. Roles are seeded once in migration 000012: `user`=1, `moderator`=2, `admin`=3. So: editing someone else's post needs level ≥2 (moderator or admin); deleting someone else's post needs level ≥3 (admin only). A user's own role/level was already attached to `user.Role` back when `GetByID` ran (it joins `roles` in the same query).

- **`getUser(ctx, userID)`** — [middleware.go:130](cmd/api/middleware.go#L130). The cache-aside read path: if Redis is disabled, go straight to `store.Users.GetByID`. If enabled, check `cacheStorage.Users.Get` first; on a cache miss (`nil, nil`), fall through to the DB and populate the cache afterward. Used both by `AuthTokenMiddleware` (on every authenticated request) and `getUserHandler`.

- **`RateLimiterMiddleware(next)`** — see §6.

### `auth.go` — registration, login, invite (see §8 for the full walkthrough)

- **`registerUserHandler`** — validates payload, hashes password (bcrypt via `store.User.Password.Set`), generates a UUID invite token, SHA-256-hashes it, calls `store.Users.CreateAndInvite` (one DB transaction creates the user row *and* the invitation row), builds an activation URL pointing at the **frontend** (`FRONTEND_URL/confirm/<plainToken>`), sends the welcome email, and **rolls back (deletes) the user if the email fails to send** — an explicit compensating-transaction/SAGA pattern rather than relying on DB rollback, because the DB transaction already committed by the time email is attempted.

- **`createTokenHandler`** — looks up user by email (only active users match, see `GetByEmail`'s `WHERE is_active = true`), compares bcrypt hash, and on success issues a JWT with `sub`, `exp` (+3 days), `iat`, `nbf`, `iss`/`aud` = `"gophersocial"`.

### `users.go`

- **`getUserHandler`** — parses `userID` from the URL, delegates to the same `app.getUser` cache-aside helper.
- **`followUserHandler` / `unfollowUserHandler`** — see §10, which includes a real bug in how these two call the store layer.
- **`activateUserHandler`** — public, takes the plaintext token from the URL, delegates to `store.Users.Activate`.
- **`getUserFromContext(r)`** — trivial context accessor, used everywhere a handler needs "the logged-in user."

### `posts.go`

- **`createPostHandler`** — validates payload (`Title` ≤100 chars, `Content` ≤1000, `Tags` free-form slice), builds a `store.Post` with `UserID` from the authenticated context user (client cannot set the author), inserts it.
- **`getPostHandler`** — pulls post from context (already loaded), separately fetches its comments (`Comments.GetByPostID`) and attaches them, returns the combined object. Two queries, not a join.
- **`deletePostHandler`** — parses ID from URL directly (doesn't use the context post — it's a fresh delete-by-id), returns 404 via `store.ErrNotFound` if `RowsAffected == 0`. On success writes a bare `204` with `w.WriteHeader` (no envelope, unlike other endpoints).
- **`updatePostHandler`** — applies only the fields present in `UpdatePostPayload` (both `*string`, so `nil` means "don't touch this field" — a classic partial-update/PATCH pattern). Calls `app.updatePost`, which does the DB update *and* invalidates that user's Redis cache entry (`cacheStorage.Users.Delete`) — **odd choice**: it invalidates the *post author's* user cache entry, not anything post-related, since there's no post cache. ⚠️ See §9 — this handler has a missing-`return` bug.
- **`postsContextMiddleware`** — loads the post by `{postID}` once per request into context under `postCtx`; every downstream handler and `checkPostOwnership` reuses it instead of re-querying.
- **`getPostFromCtx(r)`** — [posts.go:217](cmd/api/posts.go#L217). Trivial context accessor, the `Post` counterpart to `getUserFromContext` — every handler under `/posts/{postID}` calls this instead of touching `r.Context()` directly.

### `feed.go`

- **`getUserFeedHandler`** — starts from defaults (`limit=20, offset=0, sort=desc`), overlays querystring values via `PaginatedFeedQuery.Parse`, validates the struct with the `validator` tags, then calls `store.Posts.GetUserFeed`. See §11 for the SQL behavior and an edge case where a user who follows nobody gets an **empty feed, including their own posts**.

### `health.go`
`healthCheckHandler` — returns `{status: "ok", env, version}`. No DB ping, no dependency checks — a liveness check, not a readiness check.

### `errors.go`
Eight small helpers, all following the same shape: log via zap at an appropriate level (Warn for client errors, Error for server errors), then `writeJSONError(w, status, message)`.

| Function | Status | Called from |
|---|---|---|
| `internalServerError` | 500 | anywhere an unexpected/internal error occurs — the catch-all |
| `forbiddenResponse` | 403 | `checkPostOwnership`, when the requester is neither the post's owner nor holds a high-enough role |
| `badRequestResponse` | 400 | invalid JSON, failed `Validate.Struct`, bad path params |
| `conflictResponse` | 409 | a follow that already exists (`store.ErrConflict`) |
| `notFoundResponse` | 404 | missing user/post/role lookups (`store.ErrNotFound`) |
| `unauthorizedErrorResponse` | 401 | `AuthTokenMiddleware` — missing/malformed/invalid bearer token, or inactive user |
| `unauthorizedBasicErrorResponse` | 401 | `BasicAuthMiddleware` — missing/malformed/invalid basic-auth credentials |
| `rateLimitExceededResponse` | 429 | `RateLimiterMiddleware`, once the fixed-window limit is hit |

Two behavioral details worth knowing:
- `internalServerError` and `notFoundResponse` **do not leak internal error text** to the client (`"the server encountered a problem"` / `"not found"`) — the real `err.Error()` only goes to the log.
- `badRequestResponse`, `conflictResponse`, `unauthorizedErrorResponse`, and `unauthorizedBasicErrorResponse` **do** echo `err.Error()` straight into the JSON body — fine for validation messages, but means any error passed to these helpers is client-visible; don't route sensitive errors through them.
- `unauthorizedBasicErrorResponse` additionally sets `WWW-Authenticate: Basic realm=...`, which is what makes browsers pop the native basic-auth prompt. `forbiddenResponse` and `rateLimitExceededResponse` take no `error` argument at all (there's nothing dynamic to report — the message is fixed / the `Retry-After` header carries the only variable data).

### `json.go`
- `Validate` is a package-level `*validator.Validate` (go-playground/validator), initialized once in `init()`.
- `readJSON` caps the body at `1_048_578` bytes (~1MB) via `http.MaxBytesReader`, and calls `decoder.DisallowUnknownFields()` — **unexpected fields in a request body cause a 400**, not silent ignoring.
- `writeJSON` / `writeJSONError` / `jsonResponse` — all responses are wrapped in `{"data": ...}` (success) or `{"error": "..."}` (failure) envelopes.

---

## 6. `internal/ratelimiter` — fixed-window limiter

- **`Limiter` interface** — one method, `Allow(ip string) (bool, time.Duration)`.
- **`FixedWindowRateLimiter`** — a `map[string]int` guarded by an `RWMutex`, `limit` (default 20), `window` (5s).
- **`Allow(ip)`**: `RLock`, read current count. If the IP is new or under `limit`: `Lock`, and *if this is the first time seeing this IP*, spawn a goroutine (`resetCount`) that sleeps for `window` then deletes the map entry — i.e. each IP's counter resets exactly `window` after its *first* request, not on a rolling basis. Increment and allow. If at/over `limit`: deny, telling the caller to retry after the full `window` (not the remaining time until reset — it always reports the full window duration regardless of how much has actually elapsed).
- Applied as global middleware (`RateLimiterMiddleware`, [middleware.go:154](cmd/api/middleware.go#L154)) keyed on `r.RemoteAddr` — which by the time this runs has already been rewritten by `middleware.RealIP` if `X-Forwarded-For` is present.
- **Known race**: the check (`RLock`/read) and the act (`Lock`/increment) are two separate critical sections. Under high concurrency from the same IP, several goroutines can all observe `count < limit` before any of them increments, letting the limiter briefly overshoot its cap. Minor, but real.
- 429 responses (`rateLimitExceededResponse`, errors.go) set a `Retry-After` header.

---

## 7. `internal/auth` — JWT

- **`Authenticator` interface** — `GenerateToken(claims) (string, error)`, `ValidateToken(token) (*jwt.Token, error)`.
- **`JWTAuthenticator`** — HS256 (symmetric secret) signing.
  - `GenerateToken` — straightforward `jwt.NewWithClaims` + `SignedString`.
  - `ValidateToken` — parses with `jwt.WithExpirationRequired()`, `jwt.WithValidMethods([]string{"HS256"})` (prevents an "alg: none" downgrade attack), plus audience/issuer checks.
- **`TestAuthenticator`** (`mocks.go`) — used only in tests; signs with a fixed test secret and skips audience/issuer validation entirely, so test JWTs always pass.

---

## 8. Deep dive — the full "send an invite link" flow

This is the most involved cross-layer sequence in the app. Step by step, `POST /v1/authentication/user`:

1. **Decode + validate** the payload (`username`, `email`, `password`) — `readJSON` then `Validate.Struct`.
2. **Hash the password**: `user.Password.Set(payload.Password)` runs `bcrypt.GenerateFromPassword` (cost = `bcrypt.DefaultCost` = 10). The plaintext password is briefly held in `password.text` (a `*string` field) but that field is never persisted — only `.hash` goes to the DB, and the struct's `json:"-"` tag keeps it out of any JSON responses too.
3. **Generate the invite token**: `uuid.New().String()` — a random v4 UUID, 122 bits of entropy. This is the **plaintext token**.
4. **Hash the token for storage**: `sha256.Sum256([]byte(plainToken))`, hex-encoded. The plaintext token is *never written to the database* — only its SHA-256 digest is. (SHA-256, not bcrypt, is fine here because the token itself is already high-entropy random data, unlike a human-chosen password — there's nothing to brute-force offline.)
5. **`store.Users.CreateAndInvite(ctx, user, hashToken, 72h)`** — [users.go:134](internal/store/users.go#L134) — runs inside a single DB transaction (`withTx`):
   - `Create`: `INSERT INTO users (...) VALUES (...) RETURNING id, created_at`. The role is resolved inline via a subquery (`SELECT id FROM roles WHERE name = $4`) — defaults to `"user"` if `user.Role.Name` is empty. Duplicate email/username violations are pattern-matched against the exact Postgres constraint-name error string and mapped to `ErrDuplicateEmail`/`ErrDuplicateUsername` (fragile — depends on the literal constraint names `users_email_key`/`users_username_key` from the migration, so a schema rename would silently break this error mapping).
   - `createUserInvitation`: `INSERT INTO user_invitations (token, user_id, expiry) VALUES ($1, $2, $3)` with `expiry = now() + 72h`.
   - If either insert fails, the whole transaction rolls back — you never get a user without a matching invitation, or vice versa.
   - Note the new user's `is_active` defaults to `false` at the DB level (migration 000010) — **they cannot log in or authenticate until activation**.
6. **Build the activation URL**: `fmt.Sprintf("%s/confirm/%s", app.config.frontendURL, plainToken)` — this points at the **frontend app**, not the API directly. The frontend is expected to read the token out of its own route and call the API's activate endpoint.
7. **Send the email**: `app.mailer.Send(mailer.UserWelcomeTemplate, username, email, vars, !isProdEnv)`.
   - `mailer.Client` is an interface; the wired implementation is `mailtrapClient` (`NewMailTrapClient` — errors if `apiKey` is empty). A second implementation, `SendGridMailer`, exists but is unused/commented out in `main.go`. If it *were* wired up: `NewSendgrid(apiKey, fromEmail)` builds a `sendgrid.Client`, and its `Send` renders the same templates, then retries up to `maxRetries` (3) times with a linear backoff (`time.Sleep(time.Second * time.Duration(i+1))` — 1s, 2s, 3s) on transport errors before giving up, and it *does* wire `isSandbox` straight into SendGrid's own `MailSettings.SandboxMode` (unlike `mailtrapClient`, see the bug below).
   - `Send` parses `templates/user_invitation.tmpl` (embedded into the binary via `//go:embed "templates"`), which defines two named blocks: `{{define "subject"}}` and `{{define "body"}}`. Both are executed with `vars = {Username, ActivationURL}` and rendered into buffers.
   - Builds a `gomail.Message` (From/To/Subject + HTML body) and sends it through Mailtrap's live SMTP relay (`live.smtp.mailtrap.io:587`) using the API key as the SMTP password.
   - The `isSandbox` flag passed in is `!isProdEnv` — but note: **`mailtrapClient.Send` never actually reads or uses the `isSandbox` parameter** (unlike the SendGrid implementation, which sets `MailSettings.SandboxMode`). So in this codebase, with Mailtrap wired up, every environment (dev included) sends a real email through Mailtrap's live relay — the sandbox toggle is only meaningful if you switch back to the SendGrid client.
8. **Compensating rollback on failure**: if `Send` returns an error, the handler logs it and calls `app.store.Users.Delete(ctx, user.ID)` — a second, separate transaction that deletes the user row and cascades to delete their invitation row (`UserStore.Delete` → `delete` + `deleteUserInvitations`, both inside one `withTx`). If *that* delete also fails, it's only logged — you can end up with an orphaned unconfirmed user+invitation that nobody can ever activate (no email went out) and that permanently blocks that email/username from registering again, since the uniqueness constraints still hold. This is a real, if narrow, failure mode.
9. **Response**: `201 Created` with `{User, Token: plainToken}` — meaning **the plaintext invite token is also returned directly in the API response**, not just emailed. Anyone who can see the registration response can activate the account without touching email at all (fine for local dev/testing, worth knowing for production).

**Activation**, `PUT /v1/users/activate/{token}` (public route, no auth):

1. `store.Users.Activate(ctx, token)` runs in a transaction:
   - `getUserFromInvitation`: re-hashes the plaintext token from the URL with SHA-256 and looks up `user_invitations JOIN users WHERE token = $1 AND expiry > now()`. An expired token and a wrong/tampered token produce the exact same `ErrNotFound` → the client can't distinguish "wrong link" from "link expired," which is intentional (don't leak which).
   - Sets `user.IsActive = true` and calls `update`, which — as written — rewrites `username`, `email`, and `is_active` together (`UPDATE users SET username=$1, email=$2, is_active=$3 WHERE id=$4`), even though only `is_active` actually changed; the other two are just re-written with their already-current values.
   - `deleteUserInvitations`: deletes **every** invitation row for that user (not just the one consumed) — so a token can only ever be used once, and any other stale invites for that user are swept too.
2. Returns `204 No Content`.

---

## 9. Optimistic concurrency on posts — and a real bug

`posts.version` (migration 000006) backs optimistic locking. `PostStore.Update` ([posts.go:170](internal/store/posts.go#L170)):

```sql
UPDATE posts SET title = $1, content = $2, version = version + 1
WHERE id = $3 AND version = $4
RETURNING version
```

The caller must supply the version it *last read*. If another request updated the post in between (bumping the version), this `WHERE` matches zero rows, `Scan` gets `sql.ErrNoRows`, and the store returns `ErrNotFound` — the standard "someone else already changed this, go re-fetch and retry" signal. `scripts/test_concurrency.go` exists specifically to demonstrate this: it fires two concurrent `PATCH` requests at the same post ID (one changing title, one changing content) and prints both response statuses — one should win, one should lose the race.

**⚠️ Bug**: [posts.go — `updatePostHandler`](cmd/api/posts.go#L181) doesn't `return` after handling the update error:

```go
if err := app.updatePost(ctx, post); err != nil {
    app.internalServerError(w, r, err)
}   // <- no return here

if err := app.jsonResponse(w, http.StatusOK, post); err != nil {
    app.internalServerError(w, r, err)
}
```

So on a version conflict (or any update error), the handler writes a `500` + error JSON, then **falls through and writes a second `200 OK` + post JSON to the same response**. Go's `net/http` will log `"superfluous response.WriteHeader call"` (the second status is ignored, the first — 500 — sticks), but the response body ends up with two concatenated JSON payloads. The client sees a `500` status but a malformed/double body. Worth a one-line fix (`return` after the first block) if you want clean conflict responses.

---

## 10. Follow / unfollow — and a second real bug

The `followers` table (migration 000007) has two FK columns, `user_id` and `follower_id`, both referencing `users.id`, forming a composite primary key. Nothing in the schema says which column means what — that's entirely defined by how the application writes and reads it. Tracing the actual code (not just the column names) end to end — this is also what the corrected semantics in §2's schema section are based on:

**`Follow`** — handler call: `app.store.Followers.Follow(ctx, followedID, followerUser.ID)` ([users.go:77](cmd/api/users.go#L77)) into `func Follow(ctx, followerID, userID int64)` ([followers.go:20](internal/store/followers.go#L20)):
- `followerID` (param 1) receives `followedID` — the **target** user from the URL.
- `userID` (param 2) receives `followerUser.ID` — the **actor**, i.e. whoever is logged in and clicked "follow."
- The insert is `INSERT INTO followers (user_id, follower_id) VALUES ($1, $2)` executed as `Exec(query, userID, followerID)`.
- Net effect on the row actually written: **`user_id` = the actor (follower), `follower_id` = the target (followee)** — the opposite of what the column names read as in plain English, but internally consistent.

This matches `GetUserFeed`'s join (`JOIN followers f ON f.follower_id = p.user_id ... WHERE f.user_id = $1`, [posts.go:33](internal/store/posts.go#L33)): "give me posts where the post's author (`p.user_id`) appears as `follower_id` in a row where `user_id` is me" — i.e. "posts by people I follow," which only makes sense under the *actor=user_id, target=follower_id* mapping above. So **Follow and the feed query agree with each other.**

**`Unfollow`** does not agree with them. Handler call: `app.store.Followers.Unfollow(ctx, followerUser.ID, unfollowedID)` ([users.go:116](cmd/api/users.go#L116)) into `func Unfollow(ctx, followerID, userID int64)` ([followers.go:38](internal/store/followers.go#L38)):
- `followerID` (param 1) receives `followerUser.ID` — the actor.
- `userID` (param 2) receives `unfollowedID` — the target.
- `DELETE FROM followers WHERE user_id = $1 AND follower_id = $2` executed as `Exec(query, userID, followerID)`, i.e. **`user_id` = the target, `follower_id` = the actor** — the reverse mapping from what `Follow` wrote.

**Concretely**: if user 1 follows user 2, the row written is `(user_id=1, follower_id=2)`. When user 1 later unfollows user 2, the delete looks for `(user_id=2, follower_id=1)` — a row that doesn't exist. **The delete affects zero rows, returns no error, and the API responds `204 No Content` as if it worked — but the follow relationship is never actually removed.** (If, coincidentally, user 2 also follows user 1, unfollow would delete *that* reverse relationship instead — silently unfollowing the wrong direction.) This is a genuine bug: the handler call argument order is swapped between `followUserHandler` and `unfollowUserHandler`, and the store layer doesn't normalize for it. Fix would be to make both handlers call their store method with arguments in the same order (e.g. always `(actorID, targetID)`), or rename the store params to make the mismatch obvious.

---

## 11. The feed query — join logic and an empty-feed edge case

`GetUserFeed` ([posts.go:33](internal/store/posts.go#L33)):

```sql
SELECT p.id, p.user_id, p.title, p.content, p.created_at, p.version, p.tags,
       u.username, COUNT(c.id) AS comments_count
FROM posts p
LEFT JOIN comments c ON c.post_id = p.id
LEFT JOIN users u ON p.user_id = u.id
JOIN followers f ON f.follower_id = p.user_id OR p.user_id = $1
WHERE f.user_id = $1
  AND (p.title ILIKE '%'||$4||'%' OR p.content ILIKE '%'||$4||'%')
  AND (p.tags @> $5 OR $5 = '{}')
GROUP BY p.id, u.username
ORDER BY p.created_at {asc|desc}
LIMIT $2 OFFSET $3
```

- `comments`/`users` are `LEFT JOIN`ed (so a post with zero comments still appears, contributing `COUNT(c.id)=0`).
- `followers` is an **`INNER JOIN`**, with a compound `ON` (`f.follower_id = p.user_id OR p.user_id = $1`) meant to cover two cases in one join: "the post's author is someone I follow" *or* "the post is my own." But it's still gated by `WHERE f.user_id = $1` — which, per §10's actual semantics, means "a row exists where **I** am the actor of some follow relationship."
- **Edge case**: because the join is `INNER` and the `WHERE` requires a followers-row where the current user is the actor, a brand-new user who hasn't followed anyone yet has **zero rows in `followers` as an actor** — so the join produces nothing at all, and their feed is empty **even of their own posts**, despite the `OR p.user_id = $1` clause in the `ON` condition looking like it should cover that case. The `OR` only helps once at least one qualifying `followers` row exists for other reasons; it can't manufacture a join partner out of thin air. In practice this means: "follow at least one person (even yourself, if that's ever allowed) before your own posts show up in your feed" — likely not the intended UX.
- `Search`/pagination/sort are wired end-to-end from the query string through `PaginatedFeedQuery` into this SQL. **`Since`/`Until`** are parsed (`fq.Parse` → `parseTime`) and validated as query params, but are **never referenced anywhere in the SQL** — a date-range filter that was scaffolded but never actually implemented. Passing `?since=...` currently has no effect on results.
- `PaginatedFeedQuery.Parse` ([pagination.go:20](internal/store/pagination.go#L20)) is lenient by design: if `limit` or `offset` in the querystring fails to parse as an integer, it silently keeps the existing default rather than returning an error — malformed pagination params are ignored, not rejected.

---

## 12. `internal/store` — persistence layer

`storage.go` defines `Storage` as a struct of five *interfaces* (`Posts`, `Users`, `Comments`, `Followers`, `Roles`), each satisfied by a concrete `*XStore{db *sql.DB}`. This indirection is what makes `store.NewMockStore()` possible for tests — swap in structs with no-op methods, no real DB needed. `withTx(db, ctx, fn)` is the one shared transaction helper: begins a tx, runs `fn`, rolls back on error, commits otherwise. Every multi-statement write (`CreateAndInvite`, `Activate`, `Delete` user) goes through it; single-statement writes (posts, comments, follow/unfollow) don't need it.

All queries use a shared `QueryTimeoutDuration = 5s` wrapped via `context.WithTimeout` per call — no single store call can hang the request past 5s regardless of the outer HTTP timeout (60s).

- **`users.go`** — `User` struct carries an embedded `password` (unexported fields `text *string`, `hash []byte`; `Set` bcrypt-hashes, `Compare` verifies) and an embedded `Role`. `GetByID` and `GetByEmail` both filter `is_active = true` — inactive users are invisible to every normal lookup path, not just login. `Create` (role resolution + duplicate-constraint mapping), `CreateAndInvite`, `Activate`, `getUserFromInvitation`, `createUserInvitation`, `update`, `deleteUserInvitations`, and `Delete`/`delete` are all walked step-by-step in **§8** rather than repeated here — every one of `users.go`'s exported and unexported methods is covered there.
- **`posts.go`** — covered above (§9, §11). `GetByID` doesn't filter on anything but `id` (any post, active author or not, is fetchable by ID).
- **`comments.go`** — `GetByPostID` joins `users` to embed the commenter's `username`/`id` into each `Comment.User`. `Create` is a plain insert — notably, **there's no HTTP handler wired up to call `CommentStore.Create`** (no `POST /posts/{id}/comments` route exists) — the store method exists and is exercised only by the seed script, not reachable from the live API today.
- **`followers.go`** — covered in §10.
- **`roles.go`** — single read method, `GetByName`.
- **`pagination.go`** — covered in §11.

---

## 13. `internal/store/cache` — Redis read-through cache for users

- **`NewRedisClient(addr, pw, db)`** ([redis.go:5](internal/store/cache/redis.go#L5)) — thin wrapper around `redis.NewClient`; called once from `main.go` when `REDIS_ENABLED` is true. No ping here (unlike `db.New`) — a bad address/password only surfaces on the first real command.
- **`NewRedisStorage(rdb)`** ([storage.go:18](internal/store/cache/storage.go#L18)) — wraps that client into the `Storage{Users: &UserStore{rdb}}` struct the rest of the app depends on through the `cache.Storage` interface.
- **`Storage`** wraps a single `Users` sub-interface (`Get`, `Set`, `Delete`) — no other entity is cached.
- **`UserStore.Get`** — key `user-<id>`; a Redis miss (`redis.Nil`) returns `(nil, nil)` — a **nil user with no error** is the cache-miss signal that `middleware.getUser` checks for before falling back to Postgres. A real Redis error (connection issue, etc.) is returned as an actual error and — since `getUser` doesn't special-case it — would currently cause the whole request to fail rather than gracefully falling back to the DB.
- **`UserStore.Set`** — JSON-marshals the user, `SETEX` with a **1-minute TTL** (`UserExpTime`).
- **`UserStore.Delete`** — used for explicit invalidation; currently only called from `app.updatePost` after a post edit (invalidating the *author's* cached user, not any post-related cache — see §5's note on `posts.go`).
- Because the TTL is only 60s, cache staleness is naturally bounded even without invalidation; the explicit `Delete` calls are a minor optimization on top of that, not the primary consistency mechanism.

---

## 14. `internal/db` / `internal/env`

- **`db.New`** — opens `sql.Open("postgres", addr)` (lazy — no connection yet), sets `MaxOpenConns`/`MaxIdleConns` (default 30/30) and `ConnMaxIdleTime` (parsed from a duration string, default `15m`), then does a single blocking `PingContext` with a 5s timeout to fail fast at boot if Postgres is unreachable.
- **`env.GetString/GetInt/GetBool`** — each does `os.LookupEnv`, and on missing-or-unparseable, silently returns the caller-supplied fallback. No validation, no required-var enforcement — every config value in the app has a working default, which is convenient for local dev but means a typo'd env var name in production fails silently into the default rather than erroring at boot.

---

## 15. Supporting code (tests, seeding, docs)

- **`cmd/api/test_utils.go`** — `newTestApplication` builds an `application` wired to `store.NewMockStore()`, `cache.NewMockStore()`, and `auth.TestAuthenticator{}` instead of real infra, so handler tests run without a DB/Redis/mailer. `store.NewMockStore()` (`internal/store/mocks.go`) currently only stubs `Users` — `Posts`/`Comments`/`Followers`/`Roles` are left as nil interfaces in the mock, so any handler test that touches those would panic on a nil-interface call; the two existing test files (`api_test.go`, `users_test.go`) only exercise user/auth endpoints, which is why this hasn't bitten yet.
- **`internal/db/seed.go`** — `Seed(store, db)` generates 100 fake users (one bulk transaction), 200 posts, and 500 comments from small hardcoded word lists, for local dev data. Bug of note: `generatePosts` sets `Content: titles[rand.Intn(len(contents))]` — it indexes into the `titles` slice using a random index bounded by `len(contents)`, so seeded posts get a *title* string as their content (should almost certainly read `contents[...]`). Cosmetic — only affects fake seed data, not real behavior.
- **`cmd/migrate/seed/main.go`** — thin CLI entrypoint that opens a DB connection and calls `db.Seed`.
- **`scripts/test_concurrency.go`** — standalone `package main` (not part of the server), manually fires two concurrent `PATCH /posts/13` requests to demonstrate the optimistic-locking behavior from §9.
- **`docs/docs.go`** — generated by `swaggo` from the `@Summary`/`@Router`/etc. comments above each handler; served at `/v1/swagger/*`. Not hand-maintained — regenerate rather than edit if handler signatures change.

---

## Summary of behavioral quirks found (not exhaustive, but the impactful ones)

| # | Where | What actually happens |
|---|---|---|
| 1 | `unfollowUserHandler` → `FollowerStore.Unfollow` | Argument order is swapped relative to `Follow`; unfollow silently deletes 0 rows (or the wrong reciprocal row) instead of the intended relationship. §10 |
| 2 | `updatePostHandler` | Missing `return` after an update error — sends a 500 header then appends a second 200 JSON body to the same response. §9 |
| 3 | `PostStore.GetUserFeed` | Users who follow no one see an empty feed, including their own posts, due to the `INNER JOIN` on `followers`. §11 |
| 4 | `PaginatedFeedQuery` | `since`/`until` are parsed and validated but never used in the SQL — no-op filters. §11 |
| 5 | `mailtrapClient.Send` | Ignores the `isSandbox` argument entirely — every environment sends real mail through Mailtrap's live relay (unlike the unused SendGrid implementation, which does respect it). §8 |
| 6 | `registerUserHandler` response | Returns the plaintext invite token directly in the `201` JSON body, not just via email. §8 |
| 7 | `JWTAuthenticator` | `NewJWTAuthenticator`'s struct literal assigns constructor params to the wrong-named fields (`aud`↔`iss` swapped), and `ValidateToken` checks `WithIssuer(a.aud)` instead of `a.iss`. Currently harmless only because `main.go` passes the same string for both aud and iss. §7 |
| 8 | Default config | `AUTH_TOKEN_SECRET` defaults to the literal string `"example"`, `AUTH_BASIC_USER`/`PASS` default to `admin`/`admin` — fine for local dev, dangerous if these env vars aren't overridden in production. §5, §15 |
| 9 | `FollowerStore.Follow` | If the insert fails for any reason *other* than a unique-constraint conflict, the error is silently discarded and `Follow` returns `nil` anyway. Found while designing the fix for #1. §16.1 |

**No code has been changed in the repository.** Per your request, the fixes below are written out in full — intent, exact bug mechanism, and the corrected code — but not applied. Say the word and I'll actually make the edits.

---

## 16. Proposed fixes — intent, bug, and solution

For each item: what the function is *supposed* to do, what it *actually* does today, and the exact code change that closes the gap.

### 16.1 — Follow / Unfollow write mismatched rows (findings #1 and #9)

**Intent.** `FollowerStore.Follow(ctx, followerID, followeeID)` should insert one row recording "`followerID` now follows `followeeID`." `Unfollow` should delete exactly that row. Together they should be perfect inverses: calling one after the other with the same two IDs should leave the `followers` table exactly as it was.

**The bug, mechanically.** Today the store methods are declared as `Follow(ctx, followerID, userID int64)` / `Unfollow(ctx, followerID, userID int64)` — same parameter shape, and both do `s.db.ExecContext(ctx, query, userID, followerID)` (second param → first SQL placeholder). That part is internally consistent. The break is at the **call sites**, in `cmd/api/users.go`:

```go
// followUserHandler
app.store.Followers.Follow(ctx, followedID, followerUser.ID)
//                              ^^^^^^^^^ target   ^^^^^^^^^^^^^^^ actor (logged-in user)

// unfollowUserHandler
app.store.Followers.Unfollow(ctx, followerUser.ID, unfollowedID)
//                                 ^^^^^^^^^^^^^^^ actor   ^^^^^^^^^^^^ target
```

`Follow` is called `(target, actor)`. `Unfollow` is called `(actor, target)` — **the opposite order**, for what should be the same conceptual operation. Trace it with real IDs: Alice (id 1) follows Bob (id 2).

- `Follow(ctx, 2, 1)` → inside, `followerID=2, userID=1` → `Exec(query, userID=1, followerID=2)` → `INSERT (user_id, follower_id) VALUES (1, 2)`. Row written: `user_id=1 (Alice), follower_id=2 (Bob)`.
- Later, Alice unfollows Bob: `Unfollow(ctx, 1, 2)` → inside, `followerID=1, userID=2` → `Exec(query, userID=2, followerID=1)` → `DELETE WHERE user_id=2 AND follower_id=1`.

The delete looks for `user_id=2, follower_id=1` — but the row that exists is `user_id=1, follower_id=2`. **Zero rows match.** `Unfollow` returns `nil` (no error — a 0-row `DELETE` isn't an error in `database/sql`), the handler responds `204 No Content` as if it worked, and the relationship is still there. If Bob happened to also follow Alice, the delete would instead remove *that* row — silently unfollowing the wrong direction.

Separately, `Follow`'s error handling only returns something when the driver error is specifically a Postgres unique-violation (`23505`):

```go
_, err := s.db.ExecContext(ctx, query, userID, followerID)
if err != nil {
    if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "23505" {
        return ErrConflict
    }
}
return nil   // <- any other error (bad FK, connection drop, etc.) is swallowed
```

Any other failure — e.g. `followedID` doesn't exist (FK violation), or the DB connection drops mid-request — is discarded, and the handler still reports success.

**The fix.** Give the store methods unambiguous, symmetric parameter names, make both use the exact same `(followerID, followeeID)` → `(user_id, follower_id)` mapping, and fix `Follow`'s error path to actually return non-conflict errors. Then update both handler call sites to pass arguments in the *same* order.

`internal/store/followers.go`:
```go
// Follow records that followerID has started following followeeID.
// followers stores this as (user_id, follower_id) = (followerID, followeeID).
func (s *FollowerStore) Follow(ctx context.Context, followerID, followeeID int64) error {
	query := `INSERT INTO followers (user_id, follower_id) VALUES ($1, $2)`

	ctx, cancel := context.WithTimeout(ctx, QueryTimeoutDuration)
	defer cancel()

	_, err := s.db.ExecContext(ctx, query, followerID, followeeID)
	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "23505" {
			return ErrConflict
		}
		return err // was previously swallowed
	}

	return nil
}

// Unfollow removes exactly the row Follow(followerID, followeeID) created.
func (s *FollowerStore) Unfollow(ctx context.Context, followerID, followeeID int64) error {
	query := `DELETE FROM followers WHERE user_id = $1 AND follower_id = $2`

	ctx, cancel := context.WithTimeout(ctx, QueryTimeoutDuration)
	defer cancel()

	_, err := s.db.ExecContext(ctx, query, followerID, followeeID)
	return err
}
```

`cmd/api/users.go`, `followUserHandler` (the only call site that needs to change — `unfollowUserHandler` already passes `(followerUser.ID, unfollowedID)`, which is the correct `(followerID, followeeID)` order under the new signature):

```go
// before: app.store.Followers.Follow(ctx, followedID, followerUser.ID)
if err := app.store.Followers.Follow(ctx, followerUser.ID, followedID); err != nil {
```

With this, `Follow` and `Unfollow` are true inverses regardless of call order, and any real DB error (not just conflicts) surfaces to the client as a 500 instead of a false 204.

---

### 16.2 — `updatePostHandler` sends two response bodies on error (finding #2)

**Intent.** On `PATCH /posts/{id}`, if the optimistic-lock update fails (someone else changed the post first, so `posts.version` no longer matches), the handler should send back a single, correct error response and stop.

**The bug, mechanically.**

```go
if err := app.updatePost(ctx, post); err != nil {
    app.internalServerError(w, r, err)
}   // <- falls through, no return

if err := app.jsonResponse(w, http.StatusOK, post); err != nil {
    app.internalServerError(w, r, err)
}
```

`app.internalServerError` already calls `w.WriteHeader(500)` and writes an `{"error": "..."}` body. Without a `return`, execution continues into the next block, which calls `w.WriteHeader(200)` again (Go logs `superfluous response.WriteHeader call` and ignores the second status — the `500` sticks) and then **writes a second, unrelated JSON object** (`{"data": {...post...}}`) onto the same response body, right after the error body. The client receives status `500` but a body that's two concatenated JSON documents — most JSON parsers will fail on it entirely.

**The fix.** Add the missing `return`, and — since `app.store.Posts.Update` already distinguishes "version conflict / post gone" via `store.ErrNotFound` — route that specific case to `404` instead of a generic `500`, matching the pattern `deletePostHandler` already uses:

```go
if err := app.updatePost(ctx, post); err != nil {
    switch {
    case errors.Is(err, store.ErrNotFound):
        app.notFoundResponse(w, r, err)
    default:
        app.internalServerError(w, r, err)
    }
    return // was missing
}

if err := app.jsonResponse(w, http.StatusOK, post); err != nil {
    app.internalServerError(w, r, err)
}
```

`errors` and `store` are already imported in `posts.go`, so this is a self-contained change.

---

### 16.3 / 16.4 — Empty feed for new users, and `since`/`until` doing nothing (findings #3 and #4)

**Intent.** `GetUserFeed` should return: posts authored by the current user, plus posts authored by anyone they follow, optionally narrowed by title/content search, tags, and a `created_at` date range (`since`/`until`) — paginated and sorted.

**The bug, mechanically.** The current query gates *everything* behind an `INNER JOIN` on `followers`:

```sql
FROM posts p
...
JOIN followers f ON f.follower_id = p.user_id OR p.user_id = $1
WHERE f.user_id = $1 AND ...
```

An inner join only produces a row when a matching `followers` row exists. The `WHERE f.user_id = $1` clause requires **at least one row where the current user is the follower** — regardless of the `OR p.user_id = $1` in the `ON` clause. A user who hasn't followed anyone yet has zero such rows, so the join produces nothing, and the `OR` never gets a chance to matter: **their feed is empty, including their own posts**, until they follow at least one person.

Separately, `fq.Since` / `fq.Until` are parsed from the querystring and validated, but the SQL never references them — `?since=2026-01-01` currently has zero effect on the results.

**The fix.** Stop gating on a join; check follower-ship as a condition instead, and wire in the date range with `NULL`-safe bounds so empty `since`/`until` behave as "no bound" rather than requiring conditional query building:

```sql
SELECT
    p.id, p.user_id, p.title, p.content, p.created_at, p.version, p.tags,
    u.username,
    COUNT(c.id) AS comments_count
FROM posts p
LEFT JOIN comments c ON c.post_id = p.id
LEFT JOIN users u ON p.user_id = u.id
WHERE
    (p.user_id = $1 OR p.user_id IN (SELECT follower_id FROM followers WHERE user_id = $1))
    AND (p.title ILIKE '%' || $4 || '%' OR p.content ILIKE '%' || $4 || '%')
    AND (p.tags @> $5 OR $5 = '{}')
    AND p.created_at >= COALESCE(NULLIF($6, '')::timestamptz, '-infinity')
    AND p.created_at <= COALESCE(NULLIF($7, '')::timestamptz, 'infinity')
GROUP BY p.id, u.username
ORDER BY p.created_at ` + fq.Sort + `
LIMIT $2 OFFSET $3
```

with the Go call updated to pass the two new parameters:

```go
rows, err := s.db.QueryContext(ctx, query, userID, fq.Limit, fq.Offset, fq.Search, pq.Array(fq.Tags), fq.Since, fq.Until)
```

Why this works: `p.user_id = $1` alone now unconditionally includes the user's own posts, with no dependency on `followers` having any rows at all. `p.user_id IN (SELECT follower_id FROM followers WHERE user_id = $1)` adds posts from anyone they follow (using the corrected §16.1 semantics: `user_id` = the follower, `follower_id` = who they follow) — an empty subquery result just contributes nothing, it doesn't kill the whole row set the way the inner join did. For the date bounds, `NULLIF($6, '')` turns an empty string into SQL `NULL`, and `COALESCE(..., '-infinity')` turns that `NULL` back into a value that's always true against `>=` — so an unset `since` imposes no lower bound, and symmetrically `'infinity'` imposes no upper bound on `until`; a real timestamp string in either param behaves as an actual filter.

---

### 16.5 — Mailtrap ignores the sandbox flag (finding #5)

**Intent.** `mailer.Client.Send(..., isSandbox bool)` is meant to let the caller choose, per send, whether an email actually reaches a real inbox (`isSandbox=false`, production) or is captured somewhere harmless for testing (`isSandbox=true`, dev/CI). `registerUserHandler` already computes this correctly — `app.mailer.Send(..., !isProdEnv)` — so dev/test runs pass `true`.

**The bug, mechanically.** `mailtrapClient.Send` accepts the `isSandbox` parameter but never reads it:

```go
dialer := gomail.NewDialer("live.smtp.mailtrap.io", 587, "api", m.apiKey)
```

Every call, in every environment, goes through Mailtrap's **live sending relay**. Running the API locally or in tests with a real `MAILTRAP_API_KEY` set sends real email to real inboxes every time `registerUserHandler` runs. (The unused `SendGridMailer` implementation, by contrast, does honor the flag via `MailSettings.SandboxMode`.)

**The fix.** Mailtrap's actual product has two distinct SMTP endpoints for exactly this purpose: `sandbox.smtp.mailtrap.io` (Mailtrap Testing — captures mail in a fake inbox, nothing is delivered) and `live.smtp.mailtrap.io` (Mailtrap Sending — real delivery). Select between them using the flag that's already being passed in:

```go
// Sandbox mode routes through Mailtrap's testing inbox instead of the
// live relay, so no real email is ever delivered outside production.
host := "live.smtp.mailtrap.io"
if isSandbox {
    host = "sandbox.smtp.mailtrap.io"
}

dialer := gomail.NewDialer(host, 587, "api", m.apiKey)
```

This makes the parameter that's already threaded all the way from `registerUserHandler` actually take effect, with no change needed anywhere else.

---

### 16.6 — Plaintext invite token returned in the API response (finding #6)

**Intent.** The activation token should reach the user through the email you just sent them (`registerUserHandler` already embeds it in `ActivationURL`). Echoing it in the API response body too is convenient for local development (you can activate an account without a working mail setup) but isn't something a production response should do.

**The bug, mechanically.** `UserWithToken` always carries the plaintext token, unconditionally:

```go
type UserWithToken struct {
    *store.User
    Token string `json:"token"`
}
...
userWithToken := UserWithToken{User: user, Token: plainToken}
...
app.jsonResponse(w, http.StatusCreated, userWithToken)
```

`isProdEnv` is computed later in the same function purely to decide the mailer's sandbox flag — it's never used to gate the response.

**The fix.** Compute `isProdEnv` earlier and only attach the token outside production; mark the field `omitempty` so it disappears from the JSON entirely rather than serializing as `"token":""`:

```go
type UserWithToken struct {
    *store.User
    Token string `json:"token,omitempty"`
}
```

```go
isProdEnv := app.config.env == "production"

userWithToken := UserWithToken{User: user}
if !isProdEnv {
    // Only echoed outside production, so local/test clients can activate
    // without needing a working mail setup.
    userWithToken.Token = plainToken
}
activationURL := fmt.Sprintf("%s/confirm/%s", app.config.frontendURL, plainToken)
```

(The rest of the handler — building `vars`, calling `app.mailer.Send(..., !isProdEnv)` — is unchanged; only the point where `isProdEnv` is first computed moves earlier, and the token assignment becomes conditional.)

---

### 16.7 — `JWTAuthenticator` aud/iss are swapped and cross-checked against the wrong field (finding #7)

**Intent.** `NewJWTAuthenticator(secret, aud, iss)` should store the audience and issuer in the like-named struct fields, and `ValidateToken` should check the token's `aud` claim against the authenticator's own `aud`, and the token's `iss` claim against the authenticator's own `iss` — two independent checks.

**The bug, mechanically.** The constructor's struct literal is positional and doesn't match the parameter order to the field order:

```go
type JWTAuthenticator struct {
    secret string
    aud    string
    iss    string
}

func NewJWTAuthenticator(secret, aud, iss string) *JWTAuthenticator {
    return &JWTAuthenticator{secret, iss, aud} // aud param -> iss field, iss param -> aud field
}
```

And `ValidateToken` checks the issuer using `a.aud` instead of `a.iss`:

```go
jwt.WithAudience(a.aud),
jwt.WithIssuer(a.aud),   // should be a.iss
```

Two independent bugs that currently cancel out into invisibility only because `main.go` calls `auth.NewJWTAuthenticator(cfg.auth.token.secret, cfg.auth.token.iss, cfg.auth.token.iss)` — passing the **same string** (`"gophersocial"`) for both the `aud` and `iss` parameters. Swap them all you like when both inputs are identical, the result is identical. The moment `aud` and `iss` are ever configured as genuinely different values, this silently starts either rejecting valid tokens or (worse) validating the issuer against the wrong claim.

**The fix.** Use named fields in the struct literal so the mapping can't drift again, and check `a.iss` where the issuer is meant to be checked:

```go
func NewJWTAuthenticator(secret, aud, iss string) *JWTAuthenticator {
	return &JWTAuthenticator{secret: secret, aud: aud, iss: iss}
}
```

```go
jwt.WithExpirationRequired(),
jwt.WithAudience(a.aud),
jwt.WithIssuer(a.iss), // was a.aud
jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Name}),
```

No caller needs to change — `main.go`'s call is already correct, it just wasn't landing where it looked like it was.

---

### 16.8 — Insecure defaults can reach production silently (finding #8)

**Intent.** `AUTH_TOKEN_SECRET` and `AUTH_BASIC_USER`/`AUTH_BASIC_PASS` have friendly defaults (`"example"`, `"admin"`/`"admin"`) so the app runs out of the box locally. In production, those defaults should never be reachable — the app already fails fast at boot for other missing prerequisites (no DB, no Mailtrap key); the same posture should apply here.

**The bug, mechanically.** `env.GetString` returns the fallback silently whenever the env var is unset — there's no distinction between "intentionally using the default" and "forgot to set this in prod." Nothing in `main.go` checks `cfg.env` against the auth config before starting the server, so a production deploy that forgot to set `AUTH_TOKEN_SECRET` boots fine, signs every JWT with the public string `"example"`, and gates `/debug/vars` with `admin:admin`.

**The fix.** Add the same fail-fast posture already used for the DB/mailer, right after the logger is available (so it can `logger.Fatal` like the surrounding code):

```go
// Logger
logger := zap.Must(zap.NewProduction()).Sugar()
defer logger.Sync()

// Fail fast if insecure defaults are still in place outside local dev.
if cfg.env == "production" {
    if cfg.auth.token.secret == "example" {
        logger.Fatal("AUTH_TOKEN_SECRET must be set to a non-default value in production")
    }
    if cfg.auth.basic.user == "admin" && cfg.auth.basic.pass == "admin" {
        logger.Fatal("AUTH_BASIC_USER and AUTH_BASIC_PASS must be changed from the defaults in production")
    }
}

// Main Database
db, err := db.New(...)
```

This turns a silent security footgun into a boot-time crash with a clear message — the same tradeoff the codebase already makes for "no DB connection" and "no Mailtrap key."
