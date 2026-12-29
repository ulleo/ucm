//go:build viewer_apk

package main

import _ "embed"

//go:embed build/viewer/ucm-viewer.apk
var viewerAPK []byte

//go:embed build/viewer/ucm-viewer.json
var viewerManifest []byte
