// Package migrations embeds the SQL migration files so the application can
// apply them at startup without relying on the working directory layout.
package migrations

import "embed"

// UpFS contains the forward migrations, applied in filename order.
//
//go:embed *.up.sql
var UpFS embed.FS
