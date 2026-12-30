package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

static void setDockVisible(bool visible) {
	NSApplicationActivationPolicy policy = visible ? NSApplicationActivationPolicyRegular : NSApplicationActivationPolicyAccessory;
	if (NSApp.activationPolicy != policy) {
		[NSApp setActivationPolicy:policy];
	}
}
*/
import "C"

func setDockVisible(visible bool) { C.setDockVisible(C.bool(visible)) }
