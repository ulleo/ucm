package remote

import (
	"encoding/binary"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

func protect(data []byte, seal bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errVault
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if seal {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, errVault
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	value := unsafe.Slice(out.Data, out.Size)
	defer clear(value)
	return append([]byte(nil), value...), nil
}

func desktopCredentialStore() credentialStore {
	return credentialStore{
		seal: func(data []byte) ([]byte, error) { return protect(data, true) },
		open: func(data []byte) ([]byte, error) { return protect(data, false) },
	}
}

func platform(o *Options) {
	store := desktopCredentialStore()
	o.Seal, o.Open = store.seal, store.open
	var revision atomic.Uint64
	var handle windows.Handle
	changed := windows.NewCallback(func(ctx, row, kind uintptr) uintptr { revision.Add(1); return 0 })
	if windows.NotifyIpInterfaceChange(windows.AF_INET, changed, nil, false, &handle) == nil {
		o.StopMonitor = func() { windows.CancelMibChangeNotify2(handle) }
	}
	o.Interfaces = func() []Interface { return interfaces(routerSignatures(), revision.Load()) }
	o.Publish = publish
}

// A network GUID alone can belong to an unclassified connection. Also
// require a known default router and its MAC on this particular adapter.
func routerSignatures() map[int]string {
	size := uint32(15 << 10)
	var first *windows.IpAdapterAddresses
	for {
		buf := make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		break
	}
	neighbors := neighborTable()
	signatures := map[int]string{}
	for a := first; a != nil; a = a.Next {
		if a.FirstGatewayAddress == nil || a.NetworkGuid == (windows.GUID{}) {
			continue
		}
		ip := a.FirstGatewayAddress.Address.IP().To4()
		if ip == nil {
			continue
		}
		sig := gatewaySignature(ip, neighbors[neighbor{a.IfIndex, [4]byte(ip)}])
		if sig != "" {
			signatures[int(a.IfIndex)] = a.NetworkGuid.String() + "/" + sig
		}
	}
	return signatures
}

type neighbor struct {
	index uint32
	ip    [4]byte
}

var getIPNetTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetIpNetTable")

// GetIpNetTable supplies an IPv4 MIB_IPNETTABLE (DWORD count and
// MIB_IPNETROW entries). Read this cache only, without sending ARP probes.
func neighborTable() map[neighbor][]byte {
	var size uint32
	getIPNetTable.Call(0, uintptr(unsafe.Pointer(&size)), 0)
	if size < 4 {
		return nil
	}
	data := make([]byte, size)
	result, _, _ := getIPNetTable.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)), 0)
	if result != 0 {
		return nil
	}
	word := binary.LittleEndian.Uint32
	count := word(data)
	out := make(map[neighbor][]byte)
	for p := data[4:]; count > 0 && len(p) >= 24; p = p[24:] {
		count--
		if word(p[4:]) == 6 && word(p[20:]) >= 3 {
			out[neighbor{word(p), [4]byte(p[16:20])}] = p[8:14]
		}
	}
	return out
}
