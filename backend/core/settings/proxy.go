package settings

import "regexp"

var (
	proxyHostChars   = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]*$`)
	proxyBypassChars = regexp.MustCompile(`^[A-Za-z0-9._:*/,\[\] -]*$`)
)

// proxyKeys are the network proxy options. The proxy password is not a setting: it lives in the system keychain
// (see core/netproxy), so it can never appear in the settings table, a backup or a log.
var proxyKeys = []Key{
	{Name: "proxy.mode", Kind: Enum, Default: "system", Choices: []string{"off", "system", "manual"}, Group: "proxy", Title: "Proxy", Description: "How DBView reaches the internet (driver downloads, AI providers): off goes direct, system follows HTTPS_PROXY, HTTP_PROXY and NO_PROXY, manual uses the host and port below."},
	{Name: "proxy.host", Kind: Text, Default: "", AllowedChars: proxyHostChars, Group: "proxy", Title: "Proxy host", Description: "Host name or address of the HTTP proxy (manual mode)."},
	{Name: "proxy.port", Kind: Int, Default: "0", Min: 0, Max: 65535, Group: "proxy", Title: "Proxy port", Description: "Port of the HTTP proxy, 1 to 65535 (manual mode); 0 means not set."},
	{Name: "proxy.user", Kind: Text, Default: "", Group: "proxy", Title: "Proxy user", Description: "User name for a proxy that asks for one. The password is kept in the system keychain."},
	{Name: "proxy.bypass", Kind: Text, Default: "", AllowedChars: proxyBypassChars, MaxLen: 2000, Group: "proxy", Title: "No proxy for", Description: "Hosts reached without the proxy, separated by commas: example.com (and its subdomains), *.example.com, 10.0.0.0/8, an address. localhost and loopback addresses never use the proxy."},
}
