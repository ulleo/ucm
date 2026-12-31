//go:build darwin && cgo

package remote

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation -framework Network
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <Network/Network.h>
#include <dns_sd.h>
#include <arpa/inet.h>
#include <stdatomic.h>
#include <stdlib.h>

static CFDataRef keychain(const char *account, const void *key, int length, int client) {
 CFStringRef name = CFStringCreateWithCString(NULL, account, kCFStringEncodingUTF8);
 if (!name) return NULL;
 CFMutableDictionaryRef query = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
 CFDictionarySetValue(query, kSecClass, kSecClassGenericPassword);
 CFDictionarySetValue(query, kSecAttrService, client ? CFSTR("com.ulleo.ucm.viewer.login") : CFSTR("com.ulleo.ucm.viewer.root"));
 CFDictionarySetValue(query, kSecAttrAccount, name);
 CFRelease(name);
 CFDataRef result = NULL;
 if (client && length < 0) {
  SecItemDelete(query);
 } else if (key) {
  CFDataRef data = CFDataCreate(NULL, key, length);
  CFDictionarySetValue(query, kSecValueData, data);
  if (SecItemAdd(query, NULL) == errSecSuccess) result = data;
  else CFRelease(data);
 } else {
  CFDictionarySetValue(query, kSecReturnData, kCFBooleanTrue);
  SecItemCopyMatching(query, (CFTypeRef *)&result);
 }
 CFRelease(query);
 return result;
}

static _Atomic uint64_t revision;
static nw_path_monitor_t watchPaths(void) {
 nw_path_monitor_t monitor = nw_path_monitor_create();
 nw_path_monitor_set_update_handler(monitor, ^(nw_path_t unused) { atomic_fetch_add(&revision, 1); });
 nw_path_monitor_set_queue(monitor, dispatch_get_global_queue(QOS_CLASS_UTILITY, 0));
 nw_path_monitor_start(monitor);
 return monitor;
}
static uint64_t currentRevision(void) {return atomic_load(&revision);}
static void stopWatching(nw_path_monitor_t monitor) {
 nw_path_monitor_cancel(monitor);
 nw_release(monitor);
}
static DNSServiceRef advertise(uint32_t index, const char *name, uint16_t port){
 DNSServiceRef service = NULL;
 if (DNSServiceRegister(&service, 0, index, name, "_ucm._tcp", "local.", NULL, htons(port), 0, NULL, NULL, NULL) != kDNSServiceErr_NoError) return NULL;
 return service;
}
*/
import "C"

import (
	"crypto/rand"
	"errors"
	"net"
	"unsafe"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

func desktopCredentialStore() credentialStore { return keychainStore(1) }

func keychainStore(client C.int) credentialStore {
	var store credentialStore
	store.seal = func(secret []byte) ([]byte, error) {
		id := rand.Text()
		name := C.CString(id)
		defer C.free(unsafe.Pointer(name))
		item := C.keychain(name, unsafe.Pointer(&secret[0]), C.int(len(secret)), client)
		if item == 0 {
			return nil, errVault
		}
		C.CFRelease(C.CFTypeRef(item))
		return []byte(id), nil
	}
	store.open = func(id []byte) ([]byte, error) {
		name := C.CString(string(id))
		defer C.free(unsafe.Pointer(name))
		item := C.keychain(name, nil, 0, client)
		if item == 0 {
			return nil, errVault
		}
		defer C.CFRelease(C.CFTypeRef(item))
		return C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(item)), C.int(C.CFDataGetLength(item))), nil
	}
	store.remove = func(id []byte) {
		name := C.CString(string(id))
		defer C.free(unsafe.Pointer(name))
		C.keychain(name, nil, -1, client)
	}
	return store
}

func platform(o *Options) {
	store := keychainStore(0)
	o.Seal, o.Open = store.seal, store.open
	monitor := C.watchPaths()
	o.StopMonitor = func() { C.stopWatching(monitor) }
	o.Interfaces = func() []Interface { return interfaces(routerSignatures(), uint64(C.currentRevision())) }
	o.Publish = func(nic Interface, host string, port int) (func(), error) {
		name := C.CString(host)
		defer C.free(unsafe.Pointer(name))
		ref := C.advertise(C.uint32_t(nic.Index), name, C.uint16_t(port))
		if ref == nil {
			return nil, errors.New("Bonjour 注册失败")
		}
		return func() { C.DNSServiceRefDeallocate(ref) }, nil
	}
}

// Use the default router's physical address on that same interface.
// A missing route, VPN tunnel or incomplete neighbor entry cannot reauthorize.
func routerSignatures() map[int]string {
	raw, err := route.FetchRIB(unix.AF_INET, route.RIBTypeRoute, 0)
	if err != nil {
		return nil
	}
	routes, err := route.ParseRIB(route.RIBTypeRoute, raw)
	if err != nil {
		return nil
	}
	type neighbor struct {
		index int
		ip    [4]byte
	}
	gateways := map[int]neighbor{}
	hardware := map[neighbor][]byte{}
	for _, item := range routes {
		r, ok := item.(*route.RouteMessage)
		if !ok || r.Flags&unix.RTF_UP == 0 || len(r.Addrs) <= unix.RTAX_GATEWAY {
			continue
		}
		dst, ok := r.Addrs[unix.RTAX_DST].(*route.Inet4Addr)
		if !ok {
			continue
		}
		switch gateway := r.Addrs[unix.RTAX_GATEWAY].(type) {
		case *route.Inet4Addr:
			if dst.IP == [4]byte{} && r.Flags&unix.RTF_GATEWAY != 0 {
				gateways[r.Index] = neighbor{r.Index, gateway.IP}
			}
		case *route.LinkAddr:
			if r.Flags&unix.RTF_LLINFO != 0 {
				hardware[neighbor{r.Index, dst.IP}] = gateway.Addr
			}
		}
	}
	out := make(map[int]string)
	for index, gw := range gateways {
		out[index] = gatewaySignature(net.IP(gw.ip[:]), hardware[gw])
	}
	return out
}
