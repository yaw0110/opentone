// Package main builds the Android/iOS-embedded OpenTone backend as a C shared library.
//
//	CGO_ENABLED=1 go build -buildmode=c-shared -o libopentone.so ./mobile
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"unsafe"

	"github.com/yaw0110/opentone/sidecar/internal/boot"
	"github.com/yaw0110/opentone/sidecar/internal/config"
)

// OtSetPublicMusicDir must be called before OtStart. Empty keeps the private download dir.
// The path is the system music directory (not the OpenTone subdirectory).
//
//export OtSetPublicMusicDir
func OtSetPublicMusicDir(dir *C.char) {
	config.SetPublicMusicDir(C.GoString(dir))
}

//export OtStart
func OtStart(rootDir *C.char, port C.int) *C.char {
	root := C.GoString(rootDir)
	ready, err := boot.Start(boot.Options{
		Port:    int(port),
		RootDir: root,
	})
	if err != nil {
		b, _ := json.Marshal(map[string]string{"event": "error", "error": err.Error()})
		return C.CString(string(b))
	}
	return C.CString(boot.ReadyJSON(ready))
}

//export OtStop
func OtStop() {
	_ = boot.Stop()
}

//export OtFreeString
func OtFreeString(s *C.char) {
	if s != nil {
		C.free(unsafe.Pointer(s))
	}
}

func main() {}
