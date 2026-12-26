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
- NAT (`gateway.nix`): masquerade 192.168.2.0/24 → ppp0; клиентский DNS
  DNAT-ится на 77.88.8.8 (второй уровень доверия — см. split-vpn-guard);
  MSS clamp на форварде (PPPoE MTU 1492)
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
- **fail-closed при простое** (`split-vpn-guard.service`): policy-правила ниже
  auto_route sing-box (8000-9010) и выше main (32766) — форвард, который не
  забрал sing-box, блэкхолится вместо утечки в ppp0. Политика DNS трёхуровневая:
  жив sing-box → vpn-dns (DoH через VLESS); туннель лежит → dport 53 уходит
  напрямую через DNAT на 77.88.8.8; лежит и он — пизда. Уроки первой версии
  (реверт fba6a86): правила матчатся позитивно через `iif eno1` — `not iif lo`
  ловил unset-iif fib lookup'ы при валидации nexthop и валил старт sing-box
  (`add route: no route to host`); правила снимаются в ExecStopPost юнита —
  раньше удалённый юнит оставлял правило в ядре, и только ребут его смывал.
  Откат: `systemctl stop split-vpn-guard`
- TCP/UDP домашней сети по умолчанию попадает в TUN через policy routing.
  Пакеты от Keenetic на игровые порты UDP 22222, 9000–9099 и
  15000–15099 обрабатываются до sniffing. Частные адреса идут напрямую,
  остальные через game-vpn. Это правило охватывает все устройства за NAT.
  VPN DNS использует отдельный выход dns-transport на тот же сервер VLESS.
  В Grafana сравниваем STUN по udp-game и udp-vless, а dns-vpn проверяет
  DoH через VPN без кеша.
- split-metrics читает счётчики активных сокетов через `ss -HteinO`.
  Метки 0x5b01, 0x5b02 и 0x5b03 соответствуют main, game и dns.
  Метрики `split_vpn_tcp_connections` и `split_vpn_tcp_retransmissions_total`
  помогают сопоставить сбои проб с повторными передачами. Переподключение
  сбрасывает счётчик сокета, короткие соединения могут не попасть в опрос.
- `split-vpn-tcp.service` при запуске split-vpn и подключении ppp0
  добавляет маршрут /32 с метрикой 177 и `rto_min 60ms` для первого
  IPv4-адреса VLESS. Если адрес сменился без переподключения PPPoE,
  обновить маршрут можно через `sudo systemctl restart split-vpn-tcp`.
  Проверка — `ip route show dev ppp0` и `ss -tin`. Открытые соединения
  могут сохранять старый таймаут. Системный лимит приёма по умолчанию
  для новых сокетов (`net.core.rmem_default`) увеличен до 1 МиБ.
- DNS: заблокированные/openai — Cloudflare DoH через туннель; остальное — 77.88.8.8;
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

#### split-autovpn: динамический обход ТСПУ

ТСПУ режет установленные HTTPS-потоки по объёму (16–22 КБ) независимо от SNI,
поэтому desync-инструменты не помогают; спасает только маршрут через VLESS.
`split-autovpn` находит такие сайты сам и ведёт их в туннель:

1. раз в секунду читает снапшоты `clash_api` sing-box (в конфиге появился
   `clash_api` на 127.0.0.1:9120, секрет в sops `vpn/clash-api-secret`);
2. ловит на tun-трафике до 443-х портов с direct-выходом: соединения без
   прогресса (body_stall), таймауты подключения (tcp_timeout), повторы
   (retry_pattern);
3. пробит через закреплённые инбаунды sing-box (`probe-direct` 2081 /
   `probe-vpn` 2082): GET / на тот же IP с тем же SNI, чтение до EOF или
   128 КиБ; пара = direct упал, VLESS донёс;
4. две независимые пары (или 3 из 4 при смешанных) — временное правило на
   30 минут, повторное подтверждение — 6 часов, потом 24; два успешных
   direct-пробития с интервалом ≥5 минут снимают правило; 12 проб подряд
   без единой пары — домен забывается и вычищается из state (шум вроде
   телеметрии и стриминга не копится);
5. активные имена пишутся в source rule-set'ы
   `/var/lib/split-vpn/autovpn-route.json` и `autovpn-dns.json` атомарно —
   sing-box подхватывает без рестарта. Ручные списки, game-порты и antizapret
   приоритетнее автоматических. Всё из `direct`-списка `domains.json`
   (`ru`, телеметрия Apple/Google/Yandex/Microsoft, CDN VK) форсируется
   мимо туннеля и детектором не пробуется.

По умолчанию `observe = true` — детектор и пробит работают, правила не пишутся.
Команды (через control-сокет демона, read-only умеют из state-файла):
`list`, `why <domain>`, `check <domain>`, `forget <domain>`, `pause`,
`resume`, `rollback`. Метрики на 127.0.0.1:9118 (`split_autovpn_*`).
Дизайн и бенч-обоснование: `split-autovpn-plan.md`.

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

На дашборде [nucbox network](https://nucbox.saiga-darter.ts.net/d/nucbox-network)
сразу под статусами находятся четыре ряда графиков.

| Ряд | Что измеряется |
| --- | --- |
| WAN | ICMP 1.1.1.1 и 8.8.8.8 каждую секунду, TCP 1.0.0.1:443 каждые 5 с. За 5 минут сравниваем долю успешных проб, доступность экспортера и p99 успешных проб. |
| TUN и VLESS | Каждые 15 с HTTPS к github.com (direct) и cache.nixos.org/nix-cache-info (VLESS), без переходов по редиректам. STUN Binding к stun.cloudflare.com:3478 идёт через локальный UDP-вход sing-box и VLESS. |
| DNS | A github.com напрямую к 77.88.8.8 и через два локальных UDP-входа sing-box. Cold отключает кэш sing-box, warm измеряет второй запрос после прогрева. У самого резолвера запись может оставаться в кэше. |
| Host | Очереди qdisc из node_exporter, потери интерфейсов, softnet, TCP retransmits, переполнения UDP, softirq и CPU всей cgroup split-vpn. |

При `up=0` Prometheus не получил результат, при `up=1` и `probe_success=0`
сама проверка провалилась. В периоды без успешных проб p99 отсутствует.
В TUN фаза connect может завершаться локально в gVisor. Время TLS включает
ожидание удалённой стороны. Цели HTTPS разные, поэтому разница задержек
также зависит от CDN. При остановке sing-box HTTPS может пойти напрямую.
UDP RTT включает время создания сессии. Для warm-пробы выключен EDNS
только в split-metrics. В sing-box 1.14.4 запрос с OPT может пройти мимо кэша.

После выката проверить на nucbox от имени экспортера. Оба маршрута должны
показывать ppp0. Из-под обычного пользователя ожидается split-vpn.

```sh
sudo -u blackbox-exporter ip route get 1.0.0.1 ipproto tcp dport 443
sudo -u blackbox-exporter ip route get 77.88.8.8 ipproto udp dport 53
```

Эти пробы стартуют на nucbox. Состояние `eno1` показывает линк до Keenetic,
а задержки от ПК до роутеров измеряются отдельно скриптом выше.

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
