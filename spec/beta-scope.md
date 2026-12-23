# Beta scope

The beta ships `.chik` for the declarations listed here. Project AI connections
and scheduled jobs use `.chik` as their source. Routes, custom operation
addresses, and `Page<T>` stay outside the beta scope.

This page lists what the beta grammar must cover, derived from the current YAML
schema. Anything not listed here is out of scope, even though the grammar draft
describes it.

## project.chik

```text
project {
  name: "demo"
  server: typescript
  clients: [go, typescript]
  secrets: ["API_KEY"]
  storage: { assets: s3 }
  kv: { menu: results, rate: counters }
  vault: chickinfry
  realtime: chickinfry
  web_push: true
}
```

| YAML | `.chik` |
| --- | --- |
| `project.name` | `project { name: "..." }` |
| `generation.server.language` | `server: typescript` |
| `generation.server.secrets` | `secrets: ["..."]` |
| `generation.clients` | `clients: [go, typescript]` |
| `storage.<name>` | `storage: { name: s3 }` |
| `kv.<name>` | `kv: { name: results }` |
| `vault` | `vault: chickinfry` |
| `realtime` | `realtime: chickinfry` |
| `web_push` | `web_push: true` |

Web Push is off when `web_push` is omitted or set to `false`.

`realtime` is part of the beta grammar and sits inside the `project` block. Its
value is the provider name. The feature itself keeps the release lock it has
today: the grammar accepts the key, and a build without realtime enabled still
refuses it at compile time.

`realtime` takes a string now. When a provider needs per-provider settings the
value widens to "string or object", and a file written with a string stays
valid.

An AI connection names a provider and its public model snapshot.

```text
project {
  name: "demo"
  ai: { primary: { provider: "gateway", snapshot: "chik/ai/primary.json" } }
}
```

Connection names use lower snake case. Each connection declares one
`provider` and one `snapshot`, both strings. Snapshot paths are relative to
the project root. Provider keys belong in the platform's private credential
store. The compiler elaborates this record internally. The transition reader
for `chik/project.yml` does not accept AI connections.

## schema.chik

```text
databases {
  main {
    profile: postgresql
    tables {
      posts {
        columns {
          id: { type: id, default: { kind: uuid } }
          title: { type: string, default: { kind: string, literal: "Untitled" } }
          slug: { type: string }
          author: { type: id, references: { auth: user } }
          parent: { type: id }
          note: { type: string, nullable: true }
        }
        primary_key: ["id"]
        unique { by_slug { columns: ["slug"] } }
        foreign_keys {
          parent { columns: ["parent"], references: { table: "posts", columns: ["id"] } }
        }
        indexes {
          by_parent { columns: ["parent"], unique: false }
        }
        checks {
          title_present { column: title, non_blank: true }
          slug_present {
            when: { column: title, ne: { value: "Untitled" } }
            then: {
              all: [
                { column: slug, non_blank: true },
                { column: slug, ne: { column: title } },
              ],
            }
          }
        }
      }
    }
  }
}
```

`databases` holds named database blocks. A project without `databases` is
valid; when `databases` is declared, `main` is required, `main` may appear
only once, and additional database names are rejected with `CHK0601` until
multi-database projects are enabled. The old `database { ... }` block is
rejected. In YAML, `databases.main` still renders as `database`.

Values chosen from a fixed set (such as `profile`, `server`, `clients`,
`storage`, `kv`, `vault`, `realtime`, `template`, `api`, `methods`,
`account_linking`, `signup`, `email.verification`, `email.transport`,
`rate_limits.signup`, `rate_limits.signup.signal`, `collection.consent`,
question `type`, and schedule `preset`) are written without quotes.
Hyphenated values such as `email-password`, `invite-only`, and
`web-typescript` are written as one unquoted token. Quoted enum values are
rejected with a message showing the unquoted spelling. Free-form values
(names, addresses, messages, table/column/event references, and survey choice
`value` strings) keep double quotes.

Every YAML column key maps one to one: `type`, `primary_key`, `nullable`,
`unique`, `references`, `default`. Table keys: `columns`, `primary_key`,
`unique`, `foreign_keys`, `indexes`, `checks`.

A column's `primary_key: true` and a table's `primary_key` list are two
spellings of one declaration; write one of them, not both.

A table name cannot be `transaction`. The generated database handle already
uses that name for the method that runs several writes as one unit. Such a
name is reported as `CHK0203` at the table name.

A check predicate keeps the typed tree shape from YAML: `column`, `all`, `any`,
`not`, `when`, `then`, `in`, `eq`, `ne`, `lt`, `lte`, `gt`, `gte`,
`is_null`, `non_blank`.

`all` and `any` hold a list of predicates and `in` holds a list of values. A
list may stay on one line or break, with one item per line. A value keeps its
type on the way to YAML: a number stays a number, so `in: [-1, 1]` compares
with two integers, and a string that reads like another type is written in
quotes, as in `in: ["0", "true"]`.

## api.chik

A `types` block names a record for reuse in operation inputs and outputs and in
other records. YAML describes its shape where it is used. A single record
expands to `type: object` with a `fields` map under the declared field name.
A list of records expands to `type: list` with the same field map under `items`.
Inline and named records of the same shape generate the same contract.

```text
types {
  Post = { id: id, title: string }
}
services {
  posts {
    operations {
      get(id: id) -> { post: Post }
      list() -> {
        rows: Post[],
      }
      create(title: string, tags: { name: string }[]?) -> { id: id }
    }
  }
}
```

The beta operation form has no `at` address: it is a later-release feature.
`public` is the beta spelling of the YAML `public: true`. Input and output
fields keep the YAML metadata `optional`, `nullable`, `default`, object
`fields`, and list `items`.

```text
create(title: string, subtitle: string optional = "Untitled", cover: string? optional)
  -> { id: id }
```

`optional` is a word after the type. It means the caller may leave the field
out. `T?` is a different marker: the value may be null and the field is still
required, so `string? optional` means both. The word is not reserved, so a
field may be named `optional`.

`optional` applies to input fields. An output field is always present, so
`optional` there is `CHK0303`.

Prefix an operation with `public` to let a caller reach it without a session.
It maps to `services.<service>.operations.<operation>.public: true` in YAML.
An operation without the prefix is protected when the project declares
authentication.

A default is written after `=`, last on the field:

```text
create(title: string optional = "Untitled", tags: { id: id }[] optional = [], note: string? optional = null)
  -> { id: id }
```

A default requires `optional` and is allowed on input fields only. It is a
string, `null`, a list, or a record of literals, and it maps to the field's
`default` in YAML.

Prefix an operation with `internal` to declare a server-only queue target.
For example, `internal digest(topic_name: string) -> {}` maps to
`services.<service>.operations.digest.internal: true` in YAML. The operation
does not have an HTTP route.

A group says the caller sends exactly one of the fields it names. It is
written between the parameters and the arrow and maps to the operation's
`one_of` map in YAML:

```text
preview(project_id: id, contract: string optional, id: id optional) one_of(target: [contract, id])
  -> { id: id }
```

A `one_of` map inside a list field, which groups the fields of each item, has
no beta form yet.

## clients.chik

```text
clients {
  web: { template: typescript, api: full }
  admin: { template: typescript, api: full, auth: { redirect_uris: ["https://admin.example.test/done", "myapp://auth/callback"] } }
}
```

`auth.redirect_uris` lists the exact addresses a Google or GitHub sign-in may
return to in that app.

## streams.chik

```text
streams {
  orders {
    table: "order_events"
    partition_by: ["organization_id", "event_date"]
    retention_days: 90
    fields: {
      order_id: id,
      sku: string,
      note: string? optional,
    }
  }
}
```

Each named stream declares `retention_days` (`1` to `3650`), `fields`
(`id`, `string`, `timestamp`, nested records, and object lists with `?` and
`optional`, without `= default` or `one_of`), and optional `table` (unique
across all streams, defaulting to the stream name) and `partition_by` (fixed to
`["organization_id", "event_date"]`). Top-level fields cannot use the reserved
host envelope names (`event_id`, `timestamp`, `event_date`, `organization_id`,
`project_id`, `environment_id`, `release_id`). Named record types declared in a
`types` block in the same file may be referenced inside `fields`.

## analytics.chik

```text
analytics {
  events {
    order_paid {
      from: ["server"]
      fields: {
        order_id: id,
        plan: string,
      }
    }
  }
}
```

Each named event inside `events` declares `from` (a non-empty list of source
names) and optional `fields` supporting `id`, `string`, `timestamp`, `json`,
nested records, and lists, with `?` (nullable) and `optional` (default values
and `one_of` groups are not allowed). An optional `collection` section sets
`events` (`true` or `false`, default `false`) and `consent` (`required` or
`granted`, default `required`), and `collection` and `events` may appear in
either order (at most once each). Named record types declared in a `types` block
in the same file may be referenced inside `fields`.

## surveys.chik

```text
surveys {
  product_feedback {
    locales: ["en", "fr"]
    show_after: "order_paid"
    share: 25
    stop_after: 500
    text: {
      send: { en: "Send", fr: "Envoyer" },
      dismiss: { en: "Close", fr: "Fermer" },
      other: { en: "Your answer", fr: "Votre réponse" },
      failed: { en: "Could not send your answer. Try again.", fr: "Envoi impossible. Réessayez." },
    }
    questions {
      recommend {
        type: score
        question: { en: "How likely are you to recommend this product?", fr: "Recommanderiez-vous ce produit ?" }
        labels: [{ en: "Not likely", fr: "Peu probable" }, { en: "Very likely", fr: "Très probable" }]
      }
      heard_from {
        type: choice
        question: { en: "How did you first hear about us?", fr: "Comment nous avez-vous connus ?" }
        choices: [
          { value: "friend", label: { en: "Friend or colleague", fr: "Un proche" } },
          { value: "other", label: { en: "Other", fr: "Autre" }, other: true },
        ]
      }
    }
  }
  first_project {
    locales: ["en"]
    questions {
      goal {
        type: text
        required: true
        question: { en: "What do you want to make first?" }
      }
    }
  }
}
```

Each named survey declares `locales` and one or more `questions`, and optionally
`show_after`, `share` (`0` to `100`), `once` (`true` or `false`),
`stop_after` (`>= 1`) and `text` (the form's `send`, `dismiss`, `other` and
`failed` texts, one string for each of `locales`). Each question declares `type` (`score`, `choice`, or
`text`) and `question`, and optionally `required`, `labels` (two texts for
`score`) and `choices` (for `choice`). A survey with a required question
cannot use `share` or `stop_after`.

## auth.chik

```text
auth {
  methods: [email-password, google]
  origins: ["https://app.example.test"]
  account_linking: manual
  signup: open
  browser_session: false
  mfa: true
  session: { idle_timeout_seconds: 2592000 }
  email: { verification: required, transport: platform }
  rate_limits: { signup: { signal: email, max: 5, window_seconds: 60 } }
  vendor: { name: "clerk", issuer: "https://login.example.test", audience: "urn:app" }
}
```

`account_linking` applies when `methods` includes `google` or `github`. It
decides what happens when a new provider sign-in has the email address of an
existing account. `automatic`, the default, links the two after the address is
confirmed. If the provider has not confirmed it, the user first enters a code
sent to that address. `manual` refuses the sign-in. The user signs in to the
existing account and links the provider there.

`mfa` turns on multifactor authentication for sign-in. It is a boolean and defaults to off when omitted.

`vendor` names an external issuer. Its fields `name`, `issuer`, and
`audience` are strings.

Email verification is `required` unless the block sets
`email: { verification: off }`, so a block with any sign-in method needs a
place to send the link even when it has no `email` key: declare exactly one
origin, or declare `email.link_base`.

## jobs.chik

A project declares its scheduled jobs in `.chik`. Each job is a named block
inside `jobs`, and its keys say which operation to run and when.

```text
jobs {
  daily_digest {
    operation: "posts.digest"
    input: { value: "scheduled" }
    schedule: { cron: "30 9 * * *" }
    time_zone: "Asia/Seoul"
    timeout_seconds: 600
  }
  cleanup {
    operation: "posts.prune"
    schedule: { preset: hourly }
    retries: 0
    checkin_margin: 3
    failure_threshold: 2
    recovery_threshold: 4
  }
}
```

| Key | Value | Default |
| --- | --- | --- |
| `operation` | A server-only operation, written as `"service.operation"`. | Required |
| `input` | A record of the values the operation receives: strings, numbers, `true`, `false`, `null`, lists, and records. | `{}` |
| `schedule` | A record with exactly one key: `cron` with a five-field cron expression, or `preset` with `every_minute`, `hourly`, `daily`, `weekly`, or `monthly`. | Required |
| `time_zone` | An IANA time zone name. | `"UTC"` |
| `timeout_seconds` | A whole number from 1 to 600. | 300 |
| `retries` | A whole number from 0 to 10. | 2 |
| `checkin_margin` | A whole number from 1 to 40320. | 1 |
| `failure_threshold` | A whole number from 1 to 720. | 1 |
| `recovery_threshold` | A whole number from 1 to 720. | 1 |

Job names use lower snake case. A job accepts no other key, and `operation` and
`schedule` are required. Write only the keys a job changes; a key left out takes
its default.

An `input` record holds data. A bare word other than `true`, `false`, and `null`
is the string it spells, and a number is read in base ten.

A cron expression has five fields: minute, hour, day of month, month, and day
of week. Whether the operation exists and is server-only, the rest of the cron
grammar, and the time zone name are checked when the whole project is compiled.

## The control-plane key

`extensions.yml` is gone. The one thing it carried, `platform/control-plane`,
moves into `project.chik` under a key named **`capabilities`**.

```text
project {
  name: "acme"
  server: typescript
  clients: [typescript]
  capabilities: { control_plane: "platform/control-plane" }
}
```

Why this name:

| Candidate | Verdict |
| --- | --- |
| `extensions` | Excluded by the decision, and the concept is retired. |
| `plugins` | Suggests third-party code, which this is not. |
| `features` | Reads as a toggle list, not a reviewed selection. |
| `capabilities` | The design document already uses "capability" for a reviewed, provider-backed ability, and rejects an unsupported one by name. |

The value is a name-keyed map, so two entries cannot collide, and a duplicate
name is rejected. The name is the author's handle; the value is the reviewed
identifier. A name that is not in the accepted set is refused with its
position, exactly as YAML refuses an unknown capability.

## What the beta grammar does not include

| Feature | Why it waits |
| --- | --- |
| `routes` block | New capability, not in YAML today. |
| `at METHOD "path"` | New capability. |
| `Page<T>` | New capability. |
| `union(kind)` | New capability. |
| `json` | New capability. |
| `map<string, T>` | New capability. |
| A list whose element is not a record | The YAML surface declares object lists only. |

Unions and `Page` appear in the grammar draft because they are part of the
language's direction. They are not beta requirements, and a beta
implementation refuses them with `CHK0601` rather than accepting them
silently.

## Consequence for the corpus

Every case in `conformance/` must fall inside this scope. A case that exercises
a later-release feature belongs to that release, not to beta.
