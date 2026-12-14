//go:build !linux

package openwrt

import "fmt"

// lookupRoute needs Linux netlink; the router is Linux, dev machines only
// build the package.
func lookupRoute(routeQuery) (int, error) {
	return 0, fmt.Errorf("route lookup needs Linux")
}
