# Trusted admin extensions

Pressprout can embed a deployment-owned React desk with additional module views and scalar widgets. This includes a working `commerce.catalog` product inspector with bounded operator listing, private draft saves, and explicit offer publication, withdrawal and purge. See the [catalog offer workflow](../modules/commerce/catalog/README.md). It does not connect widgets to native content field schemas, enforce global SKU uniqueness, or implement stock and payments.

The compiled Go module and its admin assets belong to the site executable. There is no JavaScript upload endpoint, script URL registration, or runtime package installer. Trusted JavaScript runs with the signed-in operator's browser privileges; neither this SDK nor trusted Go modules are a sandbox. Backend permissions remain authoritative.

## Build the private SDK artifact

From the core repository's `admin` directory:

```sh
npm ci
npm run build:sdk
npm pack ./sdk-package
```

The generated, ignored `sdk-package` directory produces a private `pressprout-admin` tarball. Its existing package name is preserved; this workflow does not publish it to npm. The tarball contains `pressprout-admin/sdk`, its public declarations, `pressprout-admin/build`, styles, lazy chunks, and license notices. Consumers install that archive, rather than importing `admin/src` from the core checkout.

In an independent site frontend, install the archive and the exact React and React DOM peer versions declared by its package metadata. Keep the site's own `package-lock.json`; subsequent builds use `npm ci`. React and React DOM are peers, and the desk builder resolves every React import through the consuming site to keep one instance.

## Obtain the actual compiled package identities

Use a separate Go command before building frontend assets. It must register the same optional modules as the final executable:

```go
package main

import (
    "encoding/json"
    "os"

    "github.com/RCooLeR/Pressprout/modules/commerce/catalog"
    "github.com/RCooLeR/Pressprout/pkg/host"
)

func main() {
    manifest, err := host.DescribeAdminModules(catalog.Register)
    if err != nil {
        panic(err)
    }
    if err := json.NewEncoder(os.Stdout).Encode(manifest); err != nil {
        panic(err)
    }
}
```

For example, place it at `cmd/admin-manifest/main.go` and write UTF-8 JSON:

```sh
go run -mod=mod ./cmd/admin-manifest > modules.json
```

 An independent Go module currently consumes the core module path `pressprout`, using its own pinned local `replace` or release source resolution. No core `internal` import is necessary. Keep this command separate from the executable that embeds the frontend, so the first metadata build does not depend on assets that do not exist yet.

The helper uses the registry's real package identities. Their digest covers the canonical module manifest and owned migrations; it is not a separate JavaScript approximation or a hash of every compiled Go instruction. Module authors must maintain immutable release versions when changing behavior.

## Build a commerce desk

Copy the owned example files [commerce-desk.tsx](../admin/examples/commerce-desk.tsx), [commerce-manifest.mjs](../admin/examples/commerce-manifest.mjs), its [declaration](../admin/examples/commerce-manifest.d.mts), [commerce-values.mjs](../admin/examples/commerce-values.mjs), its [declaration](../admin/examples/commerce-values.d.mts), [commerce-quotes.tsx](../admin/examples/commerce-quotes.tsx), [commerce-quotes-values.mjs](../admin/examples/commerce-quotes-values.mjs), its [declaration](../admin/examples/commerce-quotes-values.d.mts), [commerce-orders-values.mjs](../admin/examples/commerce-orders-values.mjs), and its [declaration](../admin/examples/commerce-orders-values.d.mts) into the independent frontend. The metadata module is shared between its Node build and browser entry, without loading the application into Node.

An entry can use the public package and the local example:

```tsx
import {mountCommerceDesk} from "./commerce-desk";
import modules from "./modules.json";
import type {BackendManifest} from "pressprout-admin/sdk";

await mountCommerceDesk(document.getElementById("pressprout-admin")!, modules as BackendManifest);
```

Its Node build uses the installed SDK:

```js
import {readFile} from "node:fs/promises";
import {buildDesk} from "pressprout-admin/build";
import {commerceManifest} from "./commerce-manifest.mjs";

const modules = JSON.parse(await readFile("modules.json", "utf8"));
await buildDesk({
  entry: "main.tsx",
  outdir: "web",
  modules,
  manifest: commerceManifest(modules),
});
```

Run that script with `node build.mjs`, then build the Go executable.

Build into an empty output directory. An existing directory with files is rejected before compilation. Failed builds may leave incomplete output; use a new empty directory for the next attempt. The builder validates exact owners and declared operation IDs, local emitted imports, and the final asset inventory. It emits `admin-bundle.json` with bounded file sizes and SHA-256 hashes. Supported output is one JavaScript entry, one CSS entry, notices, and flat hash-named JavaScript chunks; import custom styles from the entry. It rejects unsupported assets and external emitted imports. These checks establish asset integrity and the declared closure, not arbitrary JavaScript behavior.

## Embed and run

After building `web`, a site executable can embed it:

```go
package main

import (
    "context"
    "embed"
    "io/fs"
    "os"

    "github.com/RCooLeR/Pressprout/modules/commerce/catalog"
    "github.com/RCooLeR/Pressprout/pkg/extension"
    "github.com/RCooLeR/Pressprout/pkg/host"
)

//go:embed web
var assets embed.FS

func main() {
    files, err := fs.Sub(assets, "web")
    if err != nil {
        panic(err)
    }
    bundle, err := host.LoadAdminBundle(files)
    if err != nil {
        panic(err)
    }
    err = host.RunWithOptions(context.Background(), os.Args, os.Stdout, host.Options{
        Modules: []func(*extension.Builder) error{catalog.Register},
        Admin: bundle,
    })
    if err != nil {
        panic(err)
    }
}
```

`LoadAdminBundle` snapshots a deployment-trusted filesystem: at most 256 assets and 32 MiB, with regular files, strict manifest JSON, exact inventory, and verified hashes. Symlinks, traversal, duplicate paths, and unsupported chunk names fail validation. The host checks each owner against its compiled registry before executing a command. Core HTML and social assets remain fixed. Approved SPA paths receive that HTML; missing chunks return 404. `host.Run` retains the stock desk behavior.

Module installation and activation remain explicit native lifecycle operations. A bundled view appears in Tools only for an unrestricted authenticated operator and the exact currently enabled package. Rebuild and deploy Go code and assets together when changing package identity.

## View and widget contracts

IDs use the owning module namespace, for example `commerce.catalog.product-inspector`. Version 1 widgets support controlled `text` and `boolean` values inside extension views. They receive desk locale, optional content locale, direction, access, readonly/disabled/busy state, required/invalid state, accessible element IDs, and a bounded validity callback. Implementations must use those IDs and provide keyboard access. Read-denied and hidden widgets receive no renderer or fallback. Missing, incompatible, or failed renderers show the authorized value readonly. Host guards prevent readonly callbacks from changing it. Validity is scoped to widget identity, including stale asynchronous reports.

Views receive localized messages, navigation through the native leave guard, a `busy` flag, a bounded busy lease, a scoped draft, and the module client. Declare exact aggregate and management IDs; string prefixes do not authorize operations. Native content field definitions do not gain a widget property in this slice. The commerce example supplies English, Ukrainian and Arabic labels, with the host’s normal fallback for other desk languages; module authors own their view translations. Framework availability, timeout, conflict, and preserved-draft messages use all 30 desk languages.

The client uses same-origin cookie authentication and existing CSRF protections. It sends exact package plus site/actor/activation-generation preconditions. These are mandatory in the SDK and optional for existing legacy clients; they never grant permission. The server checks principal identity and live module authority again under native SQL locks, including receipt replay. A catalog response alone is insufficient authority.

One view client permits one workflow at a time. A shared 15-second deadline covers catalog refresh and the subsequent operation; requests are also byte-bounded and support `AbortSignal`. Busy expiry aborts active work and releases navigation. Errors and unmount do the same. A new explicit attempt gets a fresh controller; the SDK never automatically resubmits a mutation. Command data is snapshotted before asynchronous refresh. Versions and currency minor units stay decimal strings in the public frontend contract, avoiding JavaScript integer precision loss.

Drafts stay only in tab memory, keyed by exact site, actor, package ID/version/digest, and view. Limits are 16 entries, 256 KiB per entry, and 4 MiB total. Conflicts, session loss, and module changes preserve existing drafts without handing them to another actor or package. Full reload, tab closure, and explicit disposal lose them. There is no automatic local storage, server persistence, or cross-tab recovery. A view must handle rejected draft updates and require review after conflicts or ambiguous failures.

## Verification

`npm test` includes the independent tarball consumer and SDK contracts. `npm run test:sdk:host` additionally requires the cached Go/PostgreSQL Docker images and a local browser: it builds a separate Go module using public imports, embeds real consumer assets, and checks routes, RTL, keyboard access, exact values, readonly/missing widgets, conflict/session/module draft retention, and cancellation. Database metadata/context contracts run with `scripts/test-storage.ps1 -AdminExtensionOnly`; normal managed storage runs include them as well. This feature introduces no SQL schema migration.

The shared commerce price-cart example also exports an OrderInspector for catalog 0.4 [prepared orders](commerce-orders.md). Its distinct view shows unresolved policies and an authoritative subtotal, with no sale confirmation or payment action.
