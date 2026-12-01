// Package publicaggregate contains the synthetic owned-module fixture shared by
// native Pressprout tests. It is not a bundled or installable product module.
package publicaggregate

import "embed"

// Files contains the strict descriptor and fixed owned-table migrations.
//
//go:embed module.json migrations
var Files embed.FS
