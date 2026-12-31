# Split-VPN (antizapret + openai через VLESS)

`nixos/modules/services/split-vpn/` — прозрачный egress-сплит шлюза.
Конфиг sing-box генерирует `make-singbox` (Go, `nixos/tools`) из
`domains.json`, vless-ссылки и секретов.

- **транспорт: VLESS + Reality** (gRPC, маскировка под TLS к CDN) — единственное,
  что пережило DPI в 2026-м: сток WireGuard режется, AmneziaWG 3.1 провайдер
  связи задушил по data-пакетам через ~неделю
- **sing-box** (tun `split-vpn` + `auto_route`): SNI-sniffing, DNS-хайджек;
  antizapret rule-set + openai-домены → `via-vpn`; остальное → direct;
  github.com и raw.githubusercontent.com идут напрямую для обновления списков
- TCP/UDP домашней сети по умолчанию попадает в TUN через policy routing.
  Пакеты от Keenetic на игровые порты UDP 22222, 9000–9199 и
  15000–15199 обрабатываются до sniffing. Частные адреса идут напрямую,
  остальные через game-vpn. Правило принимает и адрес Кинетика
  `192.168.2.2/32`, и адреса Home `192.168.1.0/24` после
  [отключения NAT](./runbooks/keenetic-routed.md).
  При подборе матча Fortnite 28.12.2026 запросы к UDP 15115 ушли через
  direct и завершились по тайм-ауту. При повторении сверить порт из
  `FortniteGame.log` с выходом sing-box по ID потока в `journalctl -u split-vpn`.
  VPN DNS использует отдельный выход dns-transport на тот же сервер VLESS.
  В Grafana сравниваем STUN по udp-game и udp-vless, а dns-vpn проверяет
  DoH через VPN без кеша
- DNS: заблокированные/openai — Cloudflare DoH через туннель; остальное —
  77.88.8.8; `ipv4_only`; DNS-запросы домашки (любые форварднутые :53)
  перехватываются hijack-dns — на клиентах ничего менять не нужно.
  Политика доверия при простое — в [network.md](./network.md)
- какие домены куда — `domains.json` (`vpn` / `direct` / `resolve-direct` /
  `vpn-tcp`). Всё из `direct`-списка (`ru`, телеметрия Apple/Google/Yandex/
  Microsoft, CDN VK) форсируется мимо туннеля и детектором split-autovpn
  не пробуется
- секрет `vpn/vless-uri` — vless:// ссылка целиком в sops, `make-singbox`
  парсит её в outbound (uuid/pbk/sni/sid/serviceName), при смене секрета
  сервис перезапускается сам

## Какие изменения перезапускают VPN

В [package.nix](../nixos/tools/package.nix) у каждой Go-команды свой набор
исходников. При добавлении импорта из `internal` проверь список пакетов
для команды, включая косвенные зависимости.

Изменение портов в `singboxconf` меняет только `make-singbox`.
При переключении системы `split-vpn` перезапустится вместе с зависимым
`split-vpn-tcp`. Текущие матчи могут оборваться. Правки только в коде
экспортера метрик, ARP-пробы или детектора autovpn не меняют путь
генератора. Общими остаются `go.mod`, `go.sum`, `vendor` и среда сборки.
Утилита `ruleset` нужна и для [проверки списков при старте](./antizapret-ruleset.md),
поэтому её обновление тоже затрагивает `split-vpn`.

## Тюнинг TCP

- `split-vpn-tcp.service` при запуске split-vpn и подключении ppp0
  добавляет маршрут /32 с метрикой 177 и `rto_min 60ms` для первого
  IPv4-адреса VLESS. Если адрес сменился без переподключения PPPoE,
  обновить маршрут можно через `sudo systemctl restart split-vpn-tcp`.
  Проверка — `ip route show dev ppp0` и `ss -tin`. Открытые соединения
  могут сохранять старый таймаут
- системный лимит приёма по умолчанию для новых сокетов
  (`net.core.rmem_default`) увеличен до 1 МиБ — Direct UDP-сокеты на ppp0
  переполнялись при старом лимите 208 КиБ

## Метрики сокетов

`split-metrics` читает счётчики активных сокетов через `ss -HteinO`.
Метки 0x5b01, 0x5b02 и 0x5b03 соответствуют main, game и dns.
Метрики `split_vpn_tcp_connections` и
`split_vpn_tcp_retransmissions_total` помогают сопоставить сбои проб с
повторными передачами. Переподключение сбрасывает счётчик сокета,
короткие соединения могут не попасть в опрос.

## Смена VPN-конфига провайдера

```bash
# nixos/secrets/nucbox.raw.yaml → vpn.vless-uri
task sops:encrypt
task nucbox:rebuild
```

## Грабли (не повторять)

- IPv6 до Fastly из РФ битый — v6 выключен на линках и в pppd
- PPPoE MTU 1492 — без MSS clamp форварднутые TLS-хендшейки зависают
- на гейтвее sing-box: `auto_redirect` (вне OpenWrt) и `stack: system`
  оба душат TCP — рабочая связка `auto_route` + `strict_route: false` +
  `stack: gvisor`
- udev-переименование wifi — только матч по MAC с явным `Name=`
- `PostUp/PreDown` обязаны быть в `[Interface]`
