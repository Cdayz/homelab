# Интернета нет совсем, LAN тоже

Это PPPoE. Провайдерский юнит - `pppd-isp.service`, интерфейс ppp0:

```sh
systemctl status pppd-isp
ip addr show ppp0                                # нет адреса - сессии нет
journalctl -u pppd-isp -n 50                     # LCP echo, авторизация
ethtool enp3s0 | rg Link                         # физика провайдерского порта
ping -c 3 77.88.8.8                              # через ppp0, если он поднялся
```

`persist maxfail 0 holdoff 10` - pppd сам долбится вечно. Если авторизация
валилась - логин/пароль в `net/ppp-login` / `net/ppp-password`
(secrets/nucbox.raw.yaml, смена через `task sops:encrypt`).

ppp0 поднялся, но часть сайтов недоступна - [трафик мимо
туннеля](split-vpn-bypass.md).
