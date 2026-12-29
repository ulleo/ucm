//go:build !viewer_apk

package main

// Source-only desktop development can run without the signed Android build.
var viewerAPK, viewerManifest []byte
