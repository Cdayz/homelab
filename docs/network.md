# Сеть шлюза (nucbox)

Топология:

```
провайдер (PPPoE) → enp3s0 [nucbox] eno1 → WAN[Кинетик] → LAN 192.168.1.0/24
```

nucbox терминирует PPPoE. Между ним и Кинетиком остаётся транзитная
сеть 192.168.2.0/24. Кинетик обслуживает Home 192.168.1.0/24 (DHCP, Wi-Fi,
Mesh). С 31.12.2026 NAT на `Bridge0` (Home) отключён. nucbox видит IP
клиентов, а после отката NAT будет видеть 192.168.2.2. Для ответов в Home в таблице main задан маршрут
192.168.1.0/24 через 192.168.2.2 на eno1. MAC на этом участке принадлежит
Кинетику. [Порядок перехода и отката](./runbooks/keenetic-routed.md).

Сеть настраивается через systemd-networkd (`nixos/modules/network/`):

- `enp3s0` — WAN-транспорт PPPoE: IP не нужен, линком управляет pppd
- `eno1` — 192.168.2.1/24, в сторону WAN-порта Кинетика; на Кинетике WAN —
  статика: 192.168.2.2/24, шлюз 192.168.2.1, DNS 77.88.8.8.
  Линк меряется ARP-пробой до 192.168.2.2 каждую секунду
  (`link-probe.service`, метрики `link_probe_*`, панель `LAN · link up`):
  2026-12-27 сегмент трижды молчал по 4-5 минут при живом ppp0 и без
  следов в kernel/networkd, а ICMP на WAN Keenetic отключён - поэтому
  живость меряется ARP'ом, он у Keenetic работает всегда
- PPPoE (`pppoe.nix`): `services.pppd`, peer `isp`, default route через ppp0.
  Логин и пароль целиком в sops (`net/ppp-login`, `net/ppp-password`):
  логин template'ом рендерится в опцию `user`, пара логин+пароль — в
  `/etc/ppp/{pap,chap}-secrets` (формат chap-secrets); при смене pppd
  перезапускается сам
- NAT (`gateway.nix`): masquerade для обеих подсетей на ppp0. Клиентский DNS
  DNAT-ится на 77.88.8.8 (второй уровень доверия — см. split-vpn-guard);
  MSS clamp на форварде (PPPoE MTU 1492). Для Home с ppp0 разрешён
  только ответный и связанный трафик
- ip_forward включён (нужен и tailscale exit node)
- IPv6 выключен везде (`IPv6AcceptRA=false`, `noipv6` в pppd): v6-транзит
  до части CDN (Fastly) из РФ битый

## Fail-closed при простое туннеля (`split-vpn-guard.service`)

Policy-правила ниже auto_route sing-box (8000-9010) и выше main (32766) —
форвард, который не забрал sing-box, блэкхолится вместо утечки в ppp0.
Настоящий rolling-рестарт с tun-инбаундом невозможен: каждый клиентский поток
терминируется в процессе sing-box, при рестарте сессии умирают при любой
схеме. Блэкхол гарантирует, что в окно простоя ничего не уходит мимо VPN, а
клиентские TCP-ретрансмиты сами поднимают соединения на новом tun.

Политика DNS трёхуровневая:

1. жив sing-box → vpn-dns (DoH через VLESS)
2. туннель лежит → dport 53 уходит напрямую через DNAT на 77.88.8.8
   (правила guard'а на 9998/9999 уводят dport 53 в main, DNAT — в
   `firewall.nix`)
3. лежит и он — пизда

Уроки первой версии (реверт fba6a86):

- правила матчатся позитивно через `iif eno1`. Вариант `not iif lo` ловил
  unset-iif fib lookup'ы, которые ядро делает при валидации nexthop — старт
  sing-box валился с `add route: no route to host` всё время жизни правила
- правила снимаются в `ExecStopPost` юнита. Раньше удалённый юнит оставлял
  правило в ядре — реверт коммита ничего не менял, и только ребут его смыл

Откат на живой сети: `systemctl stop split-vpn-guard` — ExecStopPost чистит
правила, ребут не нужен.

Смена PPPoE-логина/пароля:

```bash
# nixos/secrets/nucbox.raw.yaml → net.ppp-login / net.ppp-password
task sops:encrypt
task nucbox:rebuild
```
