# The `.chik` grammar

This page states the grammar an implementation must accept. It follows the
approved D1 draft and the decisions that settled the open questions. Where a
draft and a later decision disagree, the decision wins and this page records it.

## Files

A project declares up to nine role files under `chik/`:

| File | Declares |
| --- | --- |
| `api.chik` | Types, services, and routes. |
| `schema.chik` | The database profile and tables. |
| `auth.chik` | Authentication policy. |
| `project.chik` | Project name, generation targets, storage, named KV stores, named AI connections, vault, realtime, and the control-plane key. |
| `clients.chik` | Named client applications. |
| `jobs.chik` | Scheduled jobs. |
| `streams.chik` | Event streams and their target tables. |
| `analytics.chik` | Analytics events and their payload fields. |
| `surveys.chik` | In-product surveys and their delivery rules. |

Every file is UTF-8. A file may use either line ending, and a formatter
normalizes to LF.

## Lexical rules

- Whitespace is space, tab, CR, and LF.
- Line comments start with `//` and run to end of line.
- Block comments start with `/*` and end with `*/`. Nested block comments
  are not allowed.
- Comments are preserved. They are not dropped by the formatter.
- Identifiers match `[A-Za-z_][A-Za-z0-9_]*`.
- Fixed-choice values in value position are written without quotes. Words
  joined by hyphens with no surrounding whitespace (such as `email-password`,
  `invite-only`, or `web-typescript`) are read as a single value.
- Strings use double quotes and JSON escapes. `\u` escapes are accepted.
- Keywords are not reserved: a field may be named `type` or `service`.
  Position decides meaning.

## API grammar

```ebnf
api        = [types], [services], [routes] ;
types      = "types", "{", {type_decl, [semi]}, "}" ;
services   = "services", "{", {service}, "}" ;
routes     = "routes", "{", {route, [semi]}, "}" ;

type_decl  = TypeName, "=", (type | union) ;
service    = name, "{", "operations", "{", {operation, [semi]}, "}", "}" ;
operation  = ["public" | "internal"], name, "(", [fields], ")", [one_of], "->", record, ["at", method, path] ;
one_of     = "one_of", "(", group, {",", group}, [","], ")" ;
group      = name, ":", "[", name, {",", name}, [","], "]" ;
route      = name, method, path ;

fields     = field, {",", field}, [","] ;
field      = name, ":", type, ["optional"], ["=", literal] ;
literal    = string | "null" | list | literal_record ;
list       = "[", [literal, {",", literal}, [","]], "]" ;
literal_record = "{", [literal_field, {",", literal_field}, [","]], "}" ;
literal_field  = name, ":", literal ;
record     = "{", [fields], "}" ;
union      = "union", "(", name, ")", "{", variant, {variant, [semi]}, "}" ;
variant    = name, ":", record ;

type       = primary, {"[]" | "?"} ;
primary    = "id" | "string" | "timestamp" | TypeName | record
           | "map", "<", "string", ",", type, ">"
           | "Page", "<", type, ">"
           | "json" ;

method     = "GET" | "POST" | "PUT" | "PATCH" | "DELETE" | "HEAD" | "OPTIONS" ;
path       = string ;
semi       = ";" ;
```

`types`, `services`, and `routes` may each appear at most once per file.

`->` separates an operation's parameters from its result. It is not a field
colon: `title: string` declares a field, `get(...) -> ...` declares what an
operation returns.

## Separators

The separators follow the Go style the decision fixed:

- Inside a block, a line break ends an entry. Nothing else is required.
- A construct may span lines inside `{ }`, `( )`, or `[ ]`. That is the only
  place a line break does not end the construct.
- Several items on one line separate with commas.
- A semicolon is accepted where an entry ends. It is not part of the canonical
  form: the formatter removes it, as `gofmt` does.
- A trailing comma is accepted in a list, an object, or a parameter list. The
  formatter keeps it when the construct spans lines and removes it when the
  construct stays on one line.

A comment line is not an item, so it takes no trailing comma.

## Types

| Type | Meaning |
| --- | --- |
| `id` | A UUID. |
| `string` | A UTF-8 string. |
| `timestamp` | An RFC 3339 instant. |
| `TypeName` | A declared record or union. |
| `{ ... }` | An inline record. |
| `map<string, T>` | A map with string keys. |
| `Page<T>` | A page of `T`. Output only. |
| `json` | Any JSON value except `null`. |

### Modifiers

`T?` means the field is present and its value may be null. It does not mean
the field may be omitted. An omitted required field is an error.

`optional` written after a type means the caller may leave the field out. It is
a separate marker from `?`, and the two combine: `string? optional` is a
nullable field the caller may also omit. `optional` is a word in that position,
not a reserved keyword, so a field may be named `optional`.

`optional` applies to input fields only. An output field is always present, so
`optional` there is `CHK0303`.

### Defaults

A default is the value a request takes when the caller leaves the field out.
It is written last, after `=`:

```text
create(title: string, subtitle: string optional = "Untitled", note: string? optional = null) -> { id: id }
```

A default requires `optional`, and it is allowed on input fields only. Either
violation is `CHK0303`, reported at the `=`.

A default is a literal: a string, `null`, a list, or a record of literals. A
number, a boolean, or a bare name is `CHK0309`. The compiler rejects a default
that does not match the field's type, such as `null` on a field without `?`.

`T[]` is a list. `string?[]` is a list of nullable strings.
`string[]?` is a nullable list. `T[][]` is a list of lists. `T??` is an
error.

### Records

A record declares fields. A record used as a named type, a union variant, or a
list element must declare at least one field. An operation input or output may
be an empty record `{}`.
A record may be an operation parameter, an output field, a field within
another record, or a list element. An object field preserves its own name and
contains its declared fields.

### Unions

`union(kind)` produces a tagged union on the wire. Each variant contributes a
`kind` field whose value is the variant name:

```json
{"kind": "text", "text": "hello"}
```

A union has at least two variants. Tags are unique. A variant may not declare a
field named `kind`. An unknown tag is rejected; the implementation never
guesses a variant from field shape.

### Named types

A named type may refer forward. Direct and mutual recursion are rejected. Type
aliases, inheritance, and user generics are not part of the language.

### Page

`Page<T>` is a builtin that expands to `{ items: T[], next_cursor: string }`
when generated. The end of a page is `next_cursor: ""`. `Page` is allowed only
as a direct operation output field.

## Services and operations

```text
services {
  posts {
    operations {
      public get(id: id) -> { id: id, title: string } at GET "/v1/posts/{id}"
      publish(id: id) -> { id: id }
      list() -> { rows: Post[] }
    }
  }
}
```

An operation without `public` is protected when the project uses
authentication. In a project without authentication, `public` is an error.

`public` is a word, not a reserved keyword. An operation may be named
`public`, as one may be named `internal`.

Names: type names are `UpperCamelCase`. Service, operation, field, route,
stream, analytics event, survey, and union tag names are `lower_snake_case`.

### Input groups

A group says the caller sends exactly one of the fields it names. It is
written between the parameters and the arrow, so it sits with the input it
constrains:

```text
services {
  deployment {
    operations {
      preview(project_id: id, contract: string optional, id: id optional) one_of(target: [contract, id]) -> { id: id }
    }
  }
}
```

`one_of(...)` holds one or more `group: [field, ...]` pairs, separated by
commas. In YAML the clause is the operation's `one_of` map.

The compiler checks a group against the operation's input. A group names at
least two input fields. Each member is optional, has no default, and belongs
to one group only.

`one_of` is a word, not a reserved keyword. An operation may be named
`one_of`: a group clause can follow only the closing parenthesis of a
parameter list, so the two never meet.

### Addresses

`at METHOD "path"` replaces the default `POST /service.operation` address. It
does not add a second address.

The allowed methods for an addressed operation are `GET`, `POST`, `PUT`,
`PATCH`, and `DELETE`. `HEAD` and `OPTIONS` are allowed only on routes.

A path starts with `/`. Each `{name}` is a whole segment and must match an
input of type `id`, `string`, or `timestamp` that is required and not
nullable. Host, query, fragment, wildcard, regex, empty segments, dot segments,
duplicate slashes, and a trailing slash other than the root are rejected.

### Input placement

For `GET` and `DELETE`, fields other than path placeholders are sent as query
parameters. An empty string is sent as `name=`; a missing value is different
and is rejected.

For `POST`, `PUT`, and `PATCH`, fields other than path placeholders are sent as
a JSON body. A path placeholder repeated in the body, or an unexpected query
parameter, is a 400 at request time.

## Routes

```text
routes {
  payment_webhook POST "/hooks/payment"
  feed GET "/feed.xml"
}
```

A route declares a name, a method, and a path. It has no typed input or output
and no `public` selector. It receives the same context as an operation, with a
nullable session. A route is never automatically rejected for a missing
session.

Allowed methods are `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, `HEAD`, and
`OPTIONS`.

## Streams

```ebnf
streams_file  = [types], streams ;
streams       = "streams", "{", {stream}, "}" ;
stream        = name, "{", {stream_entry, [semi]}, "}" ;
stream_entry  = "fields", ":", (record | TypeName)
              | "table", ":", string
              | "partition_by", ":", "[", string, {",", string}, [","], "]"
              | "retention_days", ":", number ;
```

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
      customer: {
        email: string,
        tier: string? optional,
      }
    }
  }
}
```

`streams` declares named event streams in `chik/streams.chik`. Each stream
block specifies `retention_days` (an integer from `1` to `3650`), `fields`
(a non-empty inline `record` or a `TypeName` resolving to a non-empty record),
and optional `table` and `partition_by` settings.

- Stream names must be unique `lower_snake_case` identifiers of at most 32
  characters and cannot be `constructor` or `prototype`.
- `table` defaults to the stream name, must be a `lower_snake_case` identifier
  of at most 63 characters (not `constructor`, `prototype`, or
  `transaction`), and must be
  unique across all streams in the file (including implicit defaults).
- `partition_by` defaults to `["organization_id", "event_date"]`, and when
  written must be exactly `["organization_id", "event_date"]`.
- Stream fields allow `id`, `string`, `timestamp`, nested records `{ ... }`,
  and object lists `{ ... }[]`, with `?` (nullable) and `optional`. Default
  values (`= ...`) and `one_of` groups are not allowed on stream fields.
- Top-level field names cannot use the reserved host envelope columns
  `event_id`, `timestamp`, `event_date`, `organization_id`, `project_id`,
  `environment_id`, or `release_id`, and no field may be named `constructor` or
  `prototype`.
- A `types` block may appear in the same file to define named records
  referenced by `fields`.

## Analytics

```ebnf
analytics_file     = [types], analytics ;
analytics          = "analytics", "{", {collection_section | events_section}, "}" ;
collection_section = "collection", "{", {collection_entry, [semi]}, "}" ;
collection_entry   = "events", ":", boolean
                   | "consent", ":", ("required" | "granted") ;
events_section     = "events", "{", {analytics_event}, "}" ;
analytics_event    = name, "{", {event_entry, [semi]}, "}" ;
event_entry        = "from", ":", "[", string, {",", string}, [","], "]"
                   | "fields", ":", (record | TypeName) ;
```

```text
analytics {
  collection {
    events: true
    consent: required
  }
  events {
    order_paid {
      from: ["server"]
      fields: {
        order_id: id,
        plan: string,
        note: string? optional,
      }
    }
  }
}
```

`analytics` declares optional collection policy (`collection`) and named product
analytics events (`events`) in `chik/analytics.chik`. The `collection` and
`events` sections may appear in either order, each at most once. Event
collection defaults to disabled (`events: false`, `consent: required`). Each
event name is `lower_snake_case` and unique within the `events` block.

| Section / Key | Value | Meaning |
| --- | --- | --- |
| `collection.events` | boolean | Enables or disables analytics event capture (default `false`). |
| `collection.consent` | `required` or `granted` | Consent policy reported to clients (default `required`). |
| `events.<name>.from` | non-empty list of strings | Allowed emission origins (such as `"server"` or a named client app). |
| `events.<name>.fields` | inline `record` or `TypeName` | Optional event payload fields supporting `id`, `string`, `timestamp`, `json`, nested records `{ ... }`, and lists `{ ... }[]`, with `?` (nullable) and `optional`. Default values (`= ...`) and `one_of` groups are not allowed. |

A `types` block may appear in the same file to define named records referenced
by `fields`.

## Surveys

```ebnf
surveys_file   = surveys ;
surveys        = "surveys", "{", {survey}, "}" ;
survey         = name, "{", {survey_entry, [semi]}, "}" ;
survey_entry   = "locales", ":", "[", string, {",", string}, [","], "]"
               | "questions", "{", question, {question}, "}"
               | "show_after", ":", string
               | "share", ":", number
               | "once", ":", boolean
               | "stop_after", ":", number
               | "text", ":", "{", [form_text, {",", form_text}, [","]], "}" ;
form_text      = ("send" | "dismiss" | "other" | "failed"), ":", survey_text ;
question       = name, "{", {question_entry, [semi]}, "}" ;
question_entry = "type", ":", ("score" | "choice" | "text")
               | "required", ":", boolean
               | "question", ":", survey_text
               | "labels", ":", "[", survey_text, ",", survey_text, [","], "]"
               | "choices", ":", "[", choice, ",", choice, {",", choice}, [","], "]" ;
survey_text    = "{", name, ":", string, {",", name, ":", string}, [","], "}" ;
choice         = "{", choice_entry, {",", choice_entry}, [","], "}" ;
choice_entry   = "value", ":", string
               | "label", ":", survey_text
               | "other", ":", boolean ;
```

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

`surveys` declares named in-product surveys in `chik/surveys.chik`. Each survey
name is `lower_snake_case` and unique within the `surveys` block. A survey holds
one or more named questions, also `lower_snake_case` and unique within the
survey.

| Survey key | Value | Meaning |
| --- | --- | --- |
| `locales` | non-empty list of strings | Required. Two or three letter language codes; every text gives one string for each. The first is the default language. A regional tag such as `en-US` has no spelling here. |
| `questions` | named blocks | Required. The questions, shown in the order they are written. |
| `show_after` | string | Optional name of a moment in the application that offers the survey. The application reports the moment itself; it is not an analytics event. Without it the application opens the survey by name. |
| `share` | integer `0` to `100` | Optional percentage of eligible respondents sampled into the survey (default `100`). |
| `once` | boolean | Optional per-person ask-once flag (`true` by default). |
| `stop_after` | integer `>= 1` | Optional number of respondents after which the survey stops accepting answers. |
| `text` | form texts | Optional texts of the survey form: `send` (submit button), `dismiss` (name of the close button), `other` (name of the input beside an `other` choice) and `failed` (shown when answers could not be sent). Each is a text like `question`. One that is not written keeps its default. |

| Question key | Value | Meaning |
| --- | --- | --- |
| `type` | `score`, `choice`, or `text` | Required answer shape (`0`–`10` numeric scale, single choice from `choices`, or free text). |
| `question` | text | Required prompt displayed to the respondent. |
| `required` | boolean | Optional (`false` by default). A survey with a required question cannot use `share` or `stop_after`. |
| `labels` | two texts | Optional lower and upper endpoint labels for a `score` question. |
| `choices` | at least two choices | Required for a `choice` question. |

A choice has a `value`, which is stored and is the same in every language, and a
`label`, which is shown. A value is a unique string of lowercase letters,
digits and underscores, at most 32 characters. One choice may set `other: true`
to also collect a short text from the respondent.

## Overlap

Every address, operation or route, is checked in one table. Two addresses
overlap when one can match a request the other also matches. Examples that are
rejected:

- `/posts/{id}` and `/posts/new`
- `/posts/{id}` and `/posts/{slug}`
- `/{x}/b` and `/a/{y}`

Different methods do not overlap. There is no automatic `HEAD` fallback. An
overlap reports both declarations with file, line, column, method, and path.
Registration order never resolves a conflict.

## Comments and formatting

The formatter preserves comments and blank-line structure where it can. The
conformance corpus decides the exact bytes; see
[conformance format](conformance-format.md).

## What is not in the language

- A top-level `version` or `format` selector.
- Executable expressions, environment substitution, or imports.
- User-defined generics, type aliases, or inheritance.
- Numeric types beyond `id`, `string`, and `timestamp`.

Adding any of these is a new decision, not an implementation detail.
