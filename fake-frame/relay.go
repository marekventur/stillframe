// Added to package mobile by build.sh.
package mobile

import "github.com/borje/unframeo/internal/sdg"

// UseOnlyRelay replaces every Frameo relay with one address.
func UseOnlyRelay(host string, port int) {
	production = relay{endpoints: []sdg.Endpoint{{Host: host, Port: port}}}
}
