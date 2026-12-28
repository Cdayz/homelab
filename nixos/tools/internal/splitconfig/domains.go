// Package splitconfig defines files shared by make-singbox and split-autovpn.
package splitconfig

// Domains описывает domains.json: какие домены куда маршрутизируем.
type Domains struct {
	VPN           []string `json:"vpn"`
	VPNTCP        []string `json:"vpn-tcp"`
	ResolveDirect []string `json:"resolve-direct"`
	Direct        []string `json:"direct"`
}
