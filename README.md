# HomeLab

Репозиторий для Infrastructure-as-a-Code конфигурации домашней лаборатории.

## Особенности

- Everything as a Code - храним все в виде кода и конфигураций в репозитории
- Разделение на:
  - control-plane - личное устройство с которого управляется homelab
  - data-plane - мини-пк выступающий в роли homelab сервера

## Процесс разработки

- Вся конфигурация связанная с системой распологается в папке [nixos](./nixos/)
- Сервис-хелперы на Go: [nixos/tools](./nixos/tools/) (make-singbox, ruleset,
  secrets, split-metrics); тесты — `task tools:test`, линт — `task tools:lint`,
  формат — `task tools:fmt`
- CI: [GitHub Actions](./.github/workflows/ci.yml) — go test/vet/lint + nix eval
  конфигурации на каждый push/PR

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
- **sing-box** (tun `split-vpn` + `auto_route`): SNI-sniffing, DNS-хайджек;
  antizapret rule-set + openai-домены → `via-vpn`; остальное → direct;
  github всегда direct (иначе чинилка VPN зависит от VPN)
- TCP/UDP домашней сети по умолчанию попадает в TUN через policy routing.
  Все клиенты используют общую схему маршрутизации.
- DNS: заблокированные/openai — Quad9 DoH через туннель; остальное — 77.88.8.8;
  `ipv4_only`; DNS-запросы домашки (любые форварднутые :53) перехватываются
  hijack-dns — на клиентах ничего менять
- какие домены куда — `domains.json` (`vpn` / `direct`)
- секрет `vpn/vless-uri` — vless:// ссылка целиком в sops, `make-singbox`
  (Go, `nixos/tools`) парсит её в outbound (uuid/pbk/sni/sid/serviceName), при смене секрета
  сервис перезапускается сам

#### antizapret rule-set: самогенерация

Готовые .srs (zapret-info/z-i, savely-krasovsky) умерли в 2025-м, поэтому
`split-vpn-ruleset.service` (+timer, ежедневно 04:40) собирает список сам из
живых источников (~1.8M доменов + ~900 подсетей):

- `antifilter.download/list/domains.lst` — дамп реестра РКН (обновляется 04:30)
- `community.antifilter.download/list/community.lst` — курируемые подсети
- [1andrevich/Re-filter-lists](https://github.com/1andrevich/Re-filter-lists) —
  курируемые домены

Go-утилита `ruleset` компилирует списки в `/var/lib/split-vpn/`.
DNS выбирает сервер по `domains.srs`. Маршрутизация соединений дополнительно
использует `subnets.srs`. Это важно для sing-box 1.14, где `ip_cidr`
в DNS-правиле включает фильтрацию ответов. Из-за неё обычные запросы могли
сначала уходить к Quad9 через туннель и затем повторяться напрямую.
Домены, подпадающие только под IP-правило, теперь резолвятся напрямую.
При совпадении полученного адреса с подсетью само соединение идёт через VPN.

Перед стартом `split-vpn` команда `ruleset --bootstrap` проверяет локальные
списки независимо от возраста. Если файл повреждён, она пробует его предыдущую
версию `.prev`, затем объединённый `antizapret.srs`. Загрузка при старте
нужна только при отсутствии пригодного набора. Фоновое обновление запускается
после старта сервиса при загрузке системы и по таймеру.

Обновление сравнивает SHA-256 скомпилированных SRS. Для изменённых файлов
сохраняется предыдущая читаемая версия. Каждый файл заменяется атомарно
по отдельности. Sing-box перечитывает его без рестарта. Только переход
с объединённого списка на раздельные требует перезапуска для смены путей
в конфигурации. Время последней успешной проверки источников хранится в
`/var/lib/split-vpn/last-success`, даже если списки не изменились.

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

### Проверка задержки домашней сети

Для всех DNS-серверов sing-box 1.14+ может вернуть запись в течение 60 с
после истечения TTL и обновить её в фоне. При смене IP клиент может
получить старый адрес. Первый запрос без записи в кэше ждёт ответа DNS.

После применения на nucbox проверить маршруты. TCP и UDP по-прежнему
идут в split-vpn, контрольный ICMP — через ppp0.

```sh
ip route get 8.8.8.8 from 192.168.2.2 iif eno1 ipproto udp dport 443
ip route get 1.1.1.1 ipproto tcp dport 443
ip route get 1.1.1.1 ipproto icmp
```

На проводном ПК запустить в PowerShell перед нагрузкой. Если известен IP
комнатного роутера, добавить его через параметр `-RoomRouter`.

```powershell
Get-NetAdapter | Format-Table Name, Status, LinkSpeed
.\scripts\match-ping.ps1 -Minutes 40
```

В CSV время с часовым поясом. Сначала убедиться, что цели отвечают в простое.
Если растёт задержка уже до 192.168.1.1, проверить локальную цепочку и
счётчики ошибок портов обоих роутеров. Если до 192.168.2.1 всё стабильно,
сравнить внешние цели с секундными пробами nucbox в Grafana Explore.
Доля неудачных проб за минуту и разброс времени успешных ответов в мс
для каждой цели вычисляются так

```promql
100 * (1 - avg_over_time(probe_success{job=~"blackbox-icmp-.*"}[1m]))
1000 * stddev_over_time((probe_duration_seconds{job=~"blackbox-icmp-.*"} and on(job,instance) (probe_success == 1))[1m:1s])
```

ICMP к этим двум адресам из LAN и с nucbox идёт через main.
ICMP может ограничиваться отдельно от игрового UDP. Сверять с графиками
Packet Loss и Network RTT в самой игре.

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

### Мониторинг (`monitoring/`)

Grafana + Prometheus + node/blackbox exporters + Loki + Alloy, всё голимыми
NixOS-сервисами без контейнеров. Доступ — только через tailscale serve:
`https://nucbox.saiga-darter.ts.net` с SSO по `Tailscale-User-Login`
(auth.proxy, вход без пароля). Сам grafana слушает только loopback: ни LAN,
ни tailnet напрямую до порта не достучатся; ручной admin-логин — break-glass
через ssh-туннель (`ssh -L 3000:127.0.0.1:3000 nucbox`).

Грабли TLS: tailscaled ходит мимо tun (fwmark), а прямой путь до
Cloudflare-хостов (LE для ts.net-сертификата) с провайдерского IP задушен —
поэтому tailscaled работает через локальный прокси sing-box
(`HTTPS_PROXY=http://127.0.0.1:2080`, mixed inbound в make-singbox-конфиге).
Сходственная тема: direct-хосты через tun доезжают, а напрямую — нет.

- пробы blackbox: x.com (через туннель — «сплит жив»), github (direct),
  1.1.1.1:443 (WAN; ICMP к публичным IP через tun не ходит, поэтому TCP),
  DNS 77.88.8.8 (при поднятом tun перехватывается hijack-dns — меряет путь
  домашних клиентов); линк к Кинетику — `node_network_up{device="eno1"}`
  (Кинетик молчит на ICMP в свою WAN-сторону)
- `split-vpn-metrics` — Go-экспортер (`nixos/tools`, 127.0.0.1:9117):
  возраст последнего успешного обновления и число доменов и подсетей, рестарты sing-box, exit последнего
  ruleset-прогона; собирается на каждый скрейп прометея
- логи: alloy читает journal → Loki (7д), в дашборде панели по
  split-vpn/ruleset/pppd/tailscaled
- дашборды provision'ятся из репы: `dashboards/nucbox-network.json` (свой) +
  vendored Node Exporter Full (1860); смена JSON → рестарт grafana
- алертов нет — осознанно (при смерти сплита канал доставки алертов тоже мёртв)

Смена grafana-секретов (`nucbox.raw.yaml` → `monitoring/grafana-admin-password`,
`monitoring/grafana-secret-key`): `task sops:encrypt` + rebuild, grafana
перезапускается сама.
