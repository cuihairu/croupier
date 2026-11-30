package model

import "github.com/cuihairu/croupier/internal/common/dbtype"

// JSON is an alias of dbtype.JSON (dialect-aware: sqlserver maps to nvarchar(max),
// mysql JSON / postgres JSONB / sqlite JSON). See the dbtype package comment for
// implementation and migration background; historical note: datatypes.JSON has no type mapping
// for sqlserver, and the gorm driver falls back to the literal json, causing table creation to fail — hence this type.
type JSON = dbtype.JSON
