//go:build (!darwin && !windows) || (darwin && !cgo)

package remote

// Unsupported desktop targets cannot protect the service key.
func platform(*Options) {}

func desktopCredentialStore() credentialStore { return credentialStore{} }
