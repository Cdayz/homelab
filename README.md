# HomeLab

Репозиторий для Infrastructure-as-a-Code конфигурации домашней лаборатории.

## Особенности

- Everything as a Code - храним все в виде кода и конфигураций в репозитории
- Разделение на:
  - control-plane - личное устройство с которого управляется homelab
  - data-plane - мини-пк выступающий в роли homelab сервера

## Процесс разработки

- Вся конфигурация связанная с системой распологается в папке [nixos](./nixos/)

## Сеть (nucbox — шлюз перед роутером)

Топология:

```
провайдер (PPPoE) → enp3s0 [nucbox] eno1 → WAN[Кинетик] → LAN 192.168.1.0/24
```

nucbox терминирует PPPoE и NAT-ит сегмент 192.168.2.0/24 до Кинетика.
Домашняя сеть (DHCP, wifi) остаётся на Кинетике и не меняется.
Сеть настраивается через systemd-networkd (`nixos/modules/network/`):

- `enp3s0` — WAN-транспорт PPPoE: IP не нужен, линком управляет pppd
- `eno1` — 192.168.2.1/24, в сторону WAN-порта Кинетика; на Кинетике WAN —
  статика: 192.168.2.2/24, шлюз 192.168.2.1, DNS 77.88.8.8
- PPPoE (`pppoe.nix`): `services.pppd`, peer `isp`, default route через ppp0.
  Логин и пароль целиком в sops (`net/ppp-login`, `net/ppp-password`):
  логин template'ом рендерится в опцию `user`, пара логин+пароль — в
  `/etc/ppp/{pap,chap}-secrets` (формат chap-secrets); при смене pppd
  перезапускается сам
- NAT (`gateway.nix`): masquerade 192.168.2.0/24 → ppp0 — сеть за боксом живёт
  даже при упавшем split-vpn; MSS clamp на форварде (PPPoE MTU 1492)
- ip_forward включён (нужен и tailscale exit node)
- IPv6 выключен везде (`IPv6AcceptRA=false`, `noipv6` в pppd): v6-транзит
  до части CDN (Fastly) из РФ битый

Смена PPPoE-логина/пароля:

```bash
# nixos/secrets/nucbox.raw.yaml → net.ppp-login / net.ppp-password
task sops:encrypt
task nucbox:rebuild
```

### Split-VPN (antizapret + openai через VLESS)

`nixos/modules/services/split-vpn/` — прозрачный egress-сплит шлюза:

- **транспорт: VLESS + Reality** (gRPC, маскировка под TLS к CDN) — единственное,
  что пережило DPI в 2026-м: сток WireGuard режется, AmneziaWG 3.1 провайдер
  связи задушил по data-пакетам через ~неделю
- **sing-box** (tun `split-vpn` + `auto_redirect`): SNI-sniffing, DNS-хайджек;
  antizapret rule-set + openai-домены → `via-vpn`; остальное → direct;
  github всегда direct (иначе чинилка VPN зависит от VPN)
- сплит покрывает и форварднутый трафик домашки: весь TCP/UDP уходит в tun
  через policy-routing (auto_route); LAN-клиентам ничего настраивать не надо
- DNS: заблокированные/openai — Quad9 DoH через туннель; остальное — 77.88.8.8;
  `ipv4_only`; DNS-запросы домашки (любые форварднутые :53) перехватываются
  hijack-dns — на клиентах ничего менять
- какие домены куда — `domains.json` (`vpn` / `direct`)
- секрет `vpn/vless-uri` — vless:// ссылка целиком в sops, `make-singbox.py`
  парсит её в outbound (uuid/pbk/sni/sid/serviceName), при смене секрета
  сервис перезапускается сам

#### antizapret rule-set: самогенерация

Готовые .srs (zapret-info/z-i, savely-krasovsky) умерли в 2025-м, поэтому
`split-vpn-ruleset.service` (+timer, ежедневно 04:40) собирает список сам из
живых источников (~1.8M доменов + ~900 подсетей):

- `antifilter.download/list/domains.lst` — дамп реестра РКН (обновляется 04:30)
- `community.antifilter.download/list/community.lst` — курируемые подсети
- [1andrevich/Re-filter-lists](https://github.com/1andrevich/Re-filter-lists) —
  курируемые домены

Схема: `update-ruleset.sh` (curl всех списков) → `generate-ruleset.py`
(domains + ip_cidr → source json) → `sing-box rule-set compile` →
`/var/lib/split-vpn/antizapret.srs` → рестарт sing-box.

Смена VPN-конфига провайдера (vless-ссылка целиком):

```bash
# nixos/secrets/nucbox.raw.yaml → vpn.vless-uri
task sops:encrypt
task nucbox:rebuild
```

Грабли, на которые наступили (не повторять): IPv6 до Fastly из РФ битый — v6
выключен на линках и в pppd; PPPoE MTU 1492 — без MSS clamp форварднутые
TLS-хендшейки зависают; на гейтвее sing-box: `auto_redirect` (вне OpenWrt)
и `stack: system` оба душат TCP — рабочая связка `auto_route` +
`strict_route: false` + `stack: gvisor`; udev-переименование wifi — только
матч по MAC с явным `Name=`; `PostUp/PreDown` обязаны быть в `[Interface]`.

### Доступ с control-plane

`ssh nucbox` — 192.168.2.1 (через NAT Кинетика) или tailnet-адрес.

`/etc/hosts`:

```
192.168.2.1 nucbox   # eno1, через Кинетик
```

`~/.ssh/config`:

```
Host nucbox
	User nikita
	Port 22
	SetEnv TERM=xterm
	ConnectTimeout 3
```

Деплой: `task nucbox:rebuild`.
