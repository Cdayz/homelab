# Часть сайтов недоступна, в Grafana tun rx/tx = 0

Сплит ходит мимо туннеля. Проверки:

```sh
ip rule show | rg "9000|5200|10000"
journalctl -u split-vpn -n 50
```

Ожидаемо в правилах:

- 5200 - fwmark-нутый трафик в таблицу 2022
- 9000-9010 - воронка sing-box (9003 отправляет весь форварднутый трафик в
  tun)
- 9998/9999 - DNS fallback tier
- 10000 - blackhole iif eno1 (fail-closed при простое туннеля)

Если 9000-е пропали - sing-box жив, но правила снесены.

Действие:

```sh
sudo systemctl restart split-vpn split-vpn-guard
```

После рестарта в journalctl появляются `inbound/tun: inbound ... from
192.168.2.x`, Grafana rx/tx оживают.

Исторический корень уходов правил - networkd сносил чужие policy rules при
reload, вылечено в `307891e` (`ManageForeignRoutes=false` в networkd.conf).
Если раскололось снова - начинать с `systemd-analyze cat-config
systemd/network/networkd.conf`.

Смежные: рестарт не помог, ppp0 мёртв - [интернета нет
совсем](no-internet-pppoe.md), туннель жив а DNS нет -
[DNS сломан](dns-broken.md).
