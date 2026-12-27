# Tailscale не коннектится

tailscaled ходит через локальный прокси sing-box (HTTPS_PROXY
127.0.0.1:2080), часть control-plane задушена DPI без него:

```sh
journalctl -u tailscaled -n 50
sudo systemctl restart tailscaled                # переподключится за секунды
```

Если умер сам sing-box - tailscaled отвалится следом, чинить сплит
([трафик мимо туннеля](split-vpn-bypass.md) или
[интернета нет](no-internet-pppoe.md)), потом tailscaled.
