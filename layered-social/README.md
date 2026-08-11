# layered-social

The same application as `../` (the GopherSocial tutorial API), rewritten
with an explicit **handler → service → repository** split and
interface-first design throughout. Backend only — no swagger, no
Makefile, no CI, no web frontend.

It targets the **same database schema** as the original project (see
`../cmd/migrate/migrations`) — no new migrations here, point `DB_ADDR` at
the same Postgres database and it works against the same tables.

## Layers

```
cmd/api/main.go              composition root — the only place concrete types are built
  internal/handler            HTTP adapters: decode → call one service method → respond
    internal/handler/middleware   auth, post-loading, basic auth, rate limiting
  internal/service            business logic: validation, orchestration, authorization,
                               transaction boundaries
  internal/repository         storage interfaces (no SQL, no business rules)
    internal/repository/postgres    the only package that imports database/sql
  internal/domain             plain structs shared by every layer above
  internal/apperr             one error type + Kind, used end to end instead of each
                               layer inventing its own error handling
  internal/response           the single JSON/error-writing function every handler and
                               middleware shares
  internal/platform           infrastructure adapters behind interfaces: JWT, bcrypt,
                               Mailtrap, rate limiter, generic Redis cache, config, db
```

Dependency direction is one-way: `handler → service → repository`. A
repository never imports `service` or `handler`; a service never imports
`net/http`. Every cross-layer dependency is an interface
(`repository.UserRepository`, `service.PostService`,
`authtoken.Issuer`, `cache.Store[T]`, `mailer.Mailer`,
`ratelimiter.Limiter`, `password.Hasher`, `response.Logger`) — the
concrete implementations only get named once, in `cmd/api/main.go`.

A few things worth pointing at as examples of "interfaces at best":

- **`repository.TxManager`** (`internal/repository/tx.go`) lets
  `UserService.Register` run a create-user + create-invitation as one
  atomic operation without ever importing `database/sql` — it just calls
  `tx.WithinTx(ctx, func(ctx) error { ... })`. The transaction is attached
  to `ctx` internally (`internal/repository/postgres/store.go`); every
  repository method already reads its connection from `ctx` via a shared
  `conn()` helper, so nothing repository-side had to change to support it.
- **`cache.Store[T any]`** (`internal/platform/cache/cache.go`) is a
  generic cache written once. `UserService` uses
  `cache.Store[domain.User]`; caching a second entity later means
  `cache.NewRedisStore[domain.Post](...)`, not a new hand-written Redis
  client. Disabling the cache is `cache.NoopStore[T]{}` — no `if
  redisEnabled` branches anywhere outside `main.go`.
- **`FollowService.Follow`/`Unfollow`** and their repository counterparts
  have the identical signature `(ctx, followerID, followeeID) error`. The
  HTTP handler funnels both through one `followAction` helper. That
  symmetry is what makes it structurally impossible for the two to drift
  apart the way they did in the original (see below).

## Deliberately different from the original

This is a fresh implementation, not a byte-for-byte port, so a few things
that were bugs or rough edges in `../` are just written correctly here
instead of being reproduced:

| Original behavior | Here |
|---|---|
| `Follow`/`Unfollow` handlers passed arguments in opposite orders, so unfollow silently didn't work | Both go through one shared handler helper with the same argument order; the repository's mapping is documented and identical for both methods |
| `updatePostHandler` was missing a `return`, sometimes writing two response bodies | `PostHandler.Update` returns immediately on error, like every other handler |
| Feed was empty for a user following nobody (`INNER JOIN` on `followers`) | `PostRepo.Feed` uses `user_id = $1 OR user_id IN (subquery)` — no join required to see your own posts |
| `since`/`until` were parsed but never used in the feed query | Wired into `PostRepo.Feed` via `*time.Time` params (`nil` = unbounded) |
| Mailtrap client ignored the `isSandbox` flag — every environment sent real mail | `MailtrapMailer` switches between Mailtrap's live and sandbox SMTP hosts based on the flag |
| `JWTAuthenticator`'s constructor swapped `aud`/`iss` into the wrong struct fields | `authtoken.JWTIssuer` is built with named fields; no positional mismatch possible |
| Insecure default secrets (`AUTH_TOKEN_SECRET=example`, `admin:admin`) could reach production silently | `config.RequireSecureDefaults()` fails fast at boot in production |
| Fixed-window rate limiter had a check-then-act race between a read-lock and a write-lock | `ratelimiter.FixedWindow` does the whole check-and-increment under one lock |
| `CommentStore.Create` existed but no route ever called it | `POST /v1/posts/{postID}/comments` is wired up |

Full detail on the original bugs is in `../ARCHITECTURE.md` §10, §11, §16.

## Running it

Needs the same environment as `../` (see `../cmd/api/main.go` for the
full list of env vars this reads via `internal/platform/config`):
`DB_ADDR`, `MAILTRAP_API_KEY`, `AUTH_TOKEN_SECRET`, etc. — all have local
dev defaults except the mail API key, which is required.

```
go run ./cmd/api
```

Routes are the same as the original (`/v1/authentication/user`,
`/v1/authentication/token`, `/v1/users/...`, `/v1/posts/...`,
`/v1/health`), plus `POST /v1/posts/{postID}/comments`, which the
original never exposed despite having the repository method for it.
