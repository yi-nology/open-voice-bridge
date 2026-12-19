//go:build windows

package bluez

import (
	"context"
	"strings"
)

type DeviceStatus struct {
	Address   string
	Name      string
	Connected bool
	Paired    bool
	Trusted   bool
	Battery   int
	Vendor    string
	Product   string
}

func KnownDevices(ctx context.Context) ([]DeviceStatus, error) {
	items, err := runWinRTList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceStatus, 0, len(items))
	for _, item := range items {
		addr := strings.ToUpper(strings.TrimSpace(item.Address))
		vendor, product := vendorProductFromMAC(addr)
		out = append(out, DeviceStatus{
			Address:   addr,
			Name:      item.Name,
			Connected: item.Connected,
			Paired:    item.Paired,
			Trusted:   item.Paired,
			Battery:   -1,
			Vendor:    vendor,
			Product:   product,
		})
	}
	return out, nil
}

func Status(ctx context.Context, address string) (DeviceStatus, error) {
	devices, err := KnownDevices(ctx)
	if err != nil {
		return DeviceStatus{Address: address, Battery: -1}, err
	}
	for _, d := range devices {
		if strings.EqualFold(d.Address, address) {
			return d, nil
		}
	}
	return DeviceStatus{Address: address, Battery: -1}, nil
}

func Connect(ctx context.Context, address string) error {
	if _, err := macToUint64(address); err != nil {
		return err
	}
	// Opening a second GATT session here would conflict with the agent's active
	// WinRT bridge; validate address format and rely on the agent's transport.
	return nil
}

func Disconnect(ctx context.Context, address string) error {
	return nil
}

func vendorProductFromMAC(addr string) (string, string) {
	clean := strings.ReplaceAll(addr, ":", "")
	if len(clean) < 12 {
		return "", ""
	}
	// Xiaomi RC001/RC003 OUI prefix 54:EF / 64:CC / 4C:65; VID:PID fallback.
	if strings.HasPrefix(clean, "54EF") || strings.HasPrefix(clean, "64CC") || strings.HasPrefix(clean, "4C65") {
		return "2717", "32b8"
	}
	return "", ""
}
