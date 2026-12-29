package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

static void showInDock(void) {
	if (NSApp.activationPolicy == NSApplicationActivationPolicyAccessory) {
		[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
	}
}
*/
import "C"

// A login launch stays in the menu bar until the user opens the window.
func showInDock() { C.showInDock() }
