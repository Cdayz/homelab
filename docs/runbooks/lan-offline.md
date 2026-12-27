# LAN за Кинетиком отвалился (nucbox жив, интернет есть)

Линк eno1 - WAN-порт Кинетика. Liveness - ARP-проба linkprobe (метрики на
127.0.0.1:9119, дашборд nucbox network). Кинетик режет ICMP на WAN-порту -
пинговать его бесполезно:

```sh
ip neigh show dev eno1                           # есть ли ARP от Кинетика
ethtool eno1 | rg Link
journalctl -u link-probe -n 50
mtr -n -c 20 192.168.1.1                         # из LAN-сегмента за Кинетиком
```

Если ARP пустой - физика: порт, кабель, WAN-порт Кинетика. Сам Кинетик не
перенастроить из репо - его DHCP и wifi живут отдельно.

Общий порядок проверок - [первые пять минут](first-five-minutes.md),
детали команд - [шпаргалка](toolbox.md).
