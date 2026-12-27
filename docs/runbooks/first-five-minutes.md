# Первые пять минут при любой проблеме

Всё выполняется с control-plane через `ssh nucbox` (192.168.2.1 через
Кинетик или tailnet) либо прямо на боксе. Команды чтения безопасны, мутации
на хосте - руками и осознанно, конфиг меняется только через репо +
`task nucbox:rebuild`.

```sh
systemctl is-system-running                     # degraded уже повод копать
systemctl --failed                              # кто упал
ip -br addr                                     # ppp0, eno1, enp3s0, split-vpn на месте
ip rule show                                    # policy routing
ip route show table 2022                        # default via 172.19.0.2 dev split-vpn
```

Дашборды Grafana (tailscale serve + SSO):

- node-exporter-full - ресурсы бокса
- nucbox network - WAN/LAN/tun трафик и пробы
- nucbox-autovpn - динамика обхода ТСПУ

Что где живёт:

- сеть - `nixos/modules/network/` (gateway, firewall, pppoe)
- сплит - `nixos/modules/services/split-vpn/`, подробности в
  [../split-vpn.md](../split-vpn.md)
- мониторинг - `nixos/modules/services/monitoring/`,
  [../monitoring.md](../monitoring.md)

Дальше по симптому:

- [трафик мимо туннеля, сайты недоступны](split-vpn-bypass.md)
- [интернета нет совсем](no-internet-pppoe.md)
- [LAN за Кинетиком отвалился](lan-offline.md)
- [DNS сломан](dns-broken.md)
- [tailscale не коннектится](tailscale-down.md)
- [шпаргалка команд](toolbox.md)
