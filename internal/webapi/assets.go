package webapi

import (
	"backupmanager/internal/webui"
	"io/fs"
)

func embeddedAssets() fs.FS { return webui.Assets }
