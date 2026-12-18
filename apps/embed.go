package apps

import "embed"

//go:embed */app.yaml */template/program.yaml */template/*.sql */template/templates/* customer-value/reward/* customer-value/dormant/* */features/*.py */features/*.sql */model/*.py
var Catalog embed.FS
