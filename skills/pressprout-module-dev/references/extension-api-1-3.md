# Pressprout `pkg/extension` 1.3.0 Reference

Verified against `pkg/extension/registry.go`, `pkg/extension/jobs.go`,
`pkg/extension/migration.go`, and `pkg/extension/version.go`.

---

## 1. Complete `module.json` Schema (`RejectUnknownMembers`)

```json
{
  "id": "acme.newsletter",
  "version": "1.0.0",
  "extension_api": "^1.3.0",
  "kind": "trusted-go",
  "order": 0,
  "dependencies": {
    "core.content": "^1.0.0"
  },
  "capabilities": [
    "module.storage",
    "jobs.enqueue",
    "jobs.schedule"
  ],
  "migrations": [
    "001-create-subscribers"
  ],
  "jobs": [
    {
      "id": "acme.newsletter.send_digest",
      "queue": "default",
      "max_attempts": 5,
      "timeout_seconds": 120,
      "mcp_expose": true,
      "description": "Compile and enqueue the weekly subscriber digest for a locale."
    }
  ],
  "schedules": [
    {
      "id": "acme.newsletter.hourly_sync",
      "job": "acme.newsletter.send_digest",
      "queue": "bulk",
      "interval_seconds": 3600
    }
  ]
}
```

All supported top-level `module.json` keys:
`id`, `version`, `extension_api`, `kind`, `order`, `dependencies`,
`capabilities`, `actions`, `consumers`, `migrations`, `blocks`, `aggregates`,
`management`, `jobs`, `schedules`.

---

## 2. `extension.Handlers` Struct Fields

```go
type Handlers struct {
	Actions              map[string]Action
	Consumers            map[string]Consumer
	Renderers            map[string]BlockRenderer
	Management           map[string]ManagementCommand
	Aggregates           map[string]AggregateValidator
	PublicAggregates     map[string]PublicAggregatePresenter
	ManagementReferences map[string]ManagementReferenceSelector
	Jobs                 map[string]JobHandler
}
```

### Job Handler Signature
```go
type JobInput struct {
	SiteID    uuid.UUID
	JobID     uuid.UUID
	JobType   string
	Queue     string
	Attempt   int
	UniqueKey string
	Payload   json.RawMessage
}

type JobHandler func(context.Context, JobInput) error
```

### Block Renderer Signature (Custom Article Block)
```go
// Returns plain text (and optional safe link metadata); host escapes HTML for themes.
type BlockRenderer func(context.Context, BlockInput) (BlockOutput, error)
```

---

## 3. Embedded Migration Layout & Example

Embed migrations alongside `module.json`:
```go
//go:embed module.json migrations/*/*.sql
var moduleFiles embed.FS
```

Required file paths for `"migrations": ["001-create-subscribers"]`:
- `migrations/001-create-subscribers/postgres.sql`
- `migrations/001-create-subscribers/mysql.sql` *(also used by MariaDB)*

Example `postgres.sql` (max 64 KiB per file):
```sql
CREATE TABLE IF NOT EXISTS {{prefix}}subscribers (
    id uuid NOT NULL,
    site_id uuid NOT NULL,
    locale varchar(35) NOT NULL,
    email varchar(320) NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (id)
);
```

Example `mysql.sql`:
```sql
CREATE TABLE IF NOT EXISTS {{prefix}}subscribers (
    id binary(16) NOT NULL,
    site_id binary(16) NOT NULL,
    locale varchar(35) NOT NULL,
    email varchar(320) NOT NULL,
    created_at datetime(6) NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;
```

MySQL/MariaDB tables must end with exactly these table options; PostgreSQL
tables take none. Each file holds one statement.

### Allowed Portable SQL Column Types
- Shared: `bigint`, `boolean`, `text`, `date`, `varchar(N)`, `decimal(P,S)`
- PostgreSQL-specific: `uuid`, `bytea`, `json`, `jsonb`, `timestamptz`
- MySQL/MariaDB-specific: `mediumtext`, `longtext`, `datetime`, `datetime(6)`,
  `binary(N)`, `varbinary(N)`

---

## 4. Contract Test Pattern (`module_test.go`)

Always include a fast unit test validating that `module.json`, embedded
migrations, and `Handlers` compile cleanly into a frozen `extension.Registry`:

```go
func TestRegister(t *testing.T) {
	b := extension.NewBuilder()
	if err := Register(b); err != nil {
		t.Fatalf("Register: %v", err)
	}
	reg, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(reg.Packages()) == 0 {
		t.Fatal("expected registered module package")
	}
}
```
