package app

import "runtime"

// persistence is whether what the app keeps through the OS keyring, the
// application log and saved sessions, is kept encrypted.
type persistence int

const (
	persistUnknown persistence = iota // the keyring is still opening
	persistEncrypted
	persistFailed // the last save failed
	persistNoKeyring
	persistNoDir // no state directory
)

const persistTitle = "Data persistence"

// persistence never waits for the keyring, so Draw may call it.
func (r *Root) persistence() persistence {
	r.mu.Lock()
	cache := r.cache
	r.mu.Unlock()
	_, log := r.log.state()
	opened, volatile, failed := true, false, false
	if cache != nil {
		opened, volatile, failed = cache.state()
	}
	switch {
	case log == logUnsaved || failed:
		return persistFailed
	case log == logNoDir:
		return persistNoDir
	case log == logMemory || volatile:
		return persistNoKeyring
	case log == logOpening || !opened:
		return persistUnknown
	}
	return persistEncrypted
}

// keyringName is what encrypts on an operating system.
func keyringName(goos string) string {
	switch goos {
	case "windows":
		return "Windows DPAPI"
	case "darwin":
		return "macOS keychain"
	}
	return "Secret Service keyring"
}

// barText is the status bar's section, "" while it is not known.
func (p persistence) barText() string {
	switch p {
	case persistUnknown:
		return ""
	case persistEncrypted:
		return "Encrypted"
	}
	return "Not encrypted"
}

// card is the overview's card, if the state is known.
func (p persistence) card() (section, bool) {
	encrypted, status := fact{label: "Encrypted", value: "No"}, ""
	switch p {
	case persistUnknown:
		return section{}, false
	case persistEncrypted:
		encrypted.value, encrypted.colour = "Yes", colourOf("green")
		status = "Encrypted via " + keyringName(runtime.GOOS)
	case persistFailed:
		status = "Save failed"
	case persistNoKeyring:
		status = "No keyring"
	case persistNoDir:
		status = "No state directory"
	}
	return section{title: persistTitle, icon: glyphKey, facts: []fact{
		encrypted, {label: "Status", value: status}}}, true
}
