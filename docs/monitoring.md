# Мониторинг (`nixos/modules/services/monitoring/`)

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

## Дашборд nucbox network

На [nucbox network](https://nucbox.saiga-darter.ts.net/d/nucbox-network)
сразу под статусами находятся пять рядов графиков.

| Ряд | Что измеряется |
| --- | --- |
| WAN | ICMP 1.1.1.1 и 8.8.8.8 каждую секунду, TCP 1.0.0.1:443 каждые 5 с. За 5 минут сравниваем долю успешных проб, доступность экспортера и p99 успешных проб. |
| LAN | ARP-проба до WAN Кинетика (192.168.2.2) каждую секунду из link-probe.service: доля успешных за 5 минут и RTT ответа. Keenetic не отвечает на ICMP на WAN, поэтому линк меряется ARP'ом; провал = глухота сегмента eno1-Keenetic при живом carrier. |
| TUN и VLESS | Каждые 15 с HTTPS к github.com (direct) и cache.nixos.org/nix-cache-info (VLESS), без переходов по редиректам. STUN Binding к stun.cloudflare.com:3478 идёт через локальный UDP-вход sing-box и VLESS. |
| DNS | A github.com напрямую к 77.88.8.8 и через два локальных UDP-входа sing-box. Cold отключает кэш sing-box, warm измеряет второй запрос после прогрева. У самого резолвера запись может оставаться в кэше. |
| Host | Очереди qdisc из node_exporter, потери интерфейсов, softnet, TCP retransmits, переполнения UDP, softirq и CPU всей cgroup split-vpn. |
| Sing-box internals | Из clash API: активные UDP-потоки по outbound (direct-riot = Валорант, game-vpn = фортнайт), сумма per-flow байтов. Из debug HTTP: горутины. Из process-exporter: CPU, RSS, fds, треды процесса sing-box. |

При `up=0` Prometheus не получил результат, при `up=1` и `probe_success=0`
сама проверка провалилась. В периоды без успешных проб p99 отсутствует.
В TUN фаза connect может завершаться локально в gVisor. Время TLS включает
ожидание удалённой стороны. Цели HTTPS разные, поэтому разница задержек
также зависит от CDN. При остановке sing-box HTTPS может пойти напрямую.
UDP RTT включает время создания сессии. Для warm-пробы выключен EDNS
только в split-metrics. В sing-box 1.14.4 запрос с OPT может пройти мимо
кэша.

## Проверка маршрутов после выката

После выката проверить на nucbox от имени экспортера. Оба маршрута должны
показывать ppp0. Из-под обычного пользователя ожидается split-vpn.

```sh
sudo -u blackbox-exporter ip route get 1.0.0.1 ipproto tcp dport 443
sudo -u blackbox-exporter ip route get 77.88.8.8 ipproto udp dport 53
```

Эти пробы стартуют на nucbox. Состояние `eno1` показывает линк до Keenetic,
а сопоставление задержек от ПК с пробами описано в
[latency-check](./latency-check.md).

## Состав

- `split-vpn-metrics` — Go-экспортер (`nixos/tools`, 127.0.0.1:9117):
  возраст последнего успешного обновления и число доменов и подсетей,
  рестарты sing-box, exit последнего ruleset-прогона; плюс опрос clash API
  sing-box (`singbox_udp_flows`, `singbox_udp_flow_bytes`,
  `singbox_udp_flow_age_seconds_max`, `singbox_tcp_flows`,
  `singbox_memory_bytes` — потоки классифицируются по outbound, адреса
  пиров в лейблы не попадают) и debug HTTP sing-box
  (`singbox_goroutines`, включается `experimental.debug.listen` на
  loopback — сервер без авторизации, поэтому только 127.0.0.1); собирается
  на каждый скрейп прометея
- `process-exporter` (127.0.0.1:9256): CPU, RSS, fds и треды процесса
  sing-box (`namedprocess_namegroup_*{groupname="sing-box"}`)
- goroutines-профили и остальное — руками через `/debug/pprof/` на
  nucbox (только с самого хоста)
- логи: alloy читает journal → Loki (7д), в дашборде панели по
  split-vpn/ruleset/pppd/tailscaled
- дашборды provision'ятся из репы: `dashboards/nucbox-network.json` (свой) +
  vendored Node Exporter Full (1860); смена JSON → рестарт grafana
- алертов нет — осознанно (при смерти сплита канал доставки алертов тоже
  мёртв)

Смена grafana-секретов (`nucbox.raw.yaml` →
`monitoring/grafana-admin-password`, `monitoring/grafana-secret-key`):
`task sops:encrypt` + rebuild, grafana перезапускается сама.
