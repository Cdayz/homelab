# DNS сломан

Клиентский DNS всегда уходит на 77.88.8.8 (DNAT в firewall.nix), при живом
tun перехватывается hijack-dns по содержимому:

```sh
dig @77.88.8.8 api.z.ai                          # прямой ответ провайдерского DNS
dig @127.0.0.1 api.z.ai                          # через sing-box DNS
journalctl -u split-vpn | rg "inbound DNS" | tail -5
sudo iptables -t nat -S PREROUTING | rg "dport 53"
```

Если прямой dig отвечает, а через sing-box нет - копать DNS-конфиг sing-box
(`make-singbox`, domains.json) и его кэш.

Оба dig'а молчат и трафика в туннеле нет - сначала [трафик мимо
туннеля](split-vpn-bypass.md).
