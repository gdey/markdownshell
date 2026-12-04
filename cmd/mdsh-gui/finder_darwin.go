package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
void mdshRegisterFinderService(void);
*/
import "C"

// newFileIn is the app's Finder New mdsh Shell: the service the
// Info.plist declares calls it with the folder (or file) clicked.
// registerFinderService sets it before the app starts.
var newFileIn func(dir string)

// registerFinderService makes the app the provider of its New mdsh
// Shell service (Info.plist's NSServices), which Finder lists under
// Services when a folder or file is right-clicked. Call it before
// the app runs, on the main thread.
func registerFinderService(newFile func(dir string)) {
	newFileIn = newFile
	C.mdshRegisterFinderService()
}

//export mdshNewFileIn
func mdshNewFileIn(dir *C.char) {
	if f := newFileIn; f != nil {
		go f(C.GoString(dir))
	}
}
