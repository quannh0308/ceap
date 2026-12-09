package programs

import "embed"

//go:embed */program.yaml */gaps.sql
var Templates embed.FS
