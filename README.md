# HomeLab

Infrastructure-as-a-Code конфигурация домашней лаборатории. Мини-ПК на NixOS
(nucbox) работает шлюзом и сервером сервисов, управление ведётся с личного
устройства (control-plane).

## Как это работает

Топология сети:

```
провайдер (PPPoE) → enp3s0 [nucbox] eno1 → WAN[Кинетик] → LAN 192.168.1.0/24
```

- nucbox терминирует PPPoE и выполняет NAT на выходе в интернет.
  Кинетик обслуживает DHCP, Wi-Fi и Mesh и маршрутизирует
  [трафик Home без NAT](./docs/runbooks/keenetic-routed.md).
- весь трафик домашней сети проходит через прозрачный сплит: заблокированное
  и openai — через VLESS-туннель, остальное — напрямую
- split-autovpn сам находит сайты, которые ТСПУ душит по объёму, и ведёт их
  в туннель
- при простое туннеля клиентский трафик блэкхолится (fail-closed), а DNS
  переходит на прямой 77.88.8.8
- мониторинг (Grafana, Prometheus, Loki) доступен только через tailscale
  serve с SSO

Подробности по темам:

| Дока | О чём |
| --- | --- |
| [docs/network.md](./docs/network.md) | PPPoE, NAT, fail-closed guard, политика DNS |
| [docs/split-vpn.md](./docs/split-vpn.md) | VLESS-транспорт, sing-box, game-порты, тюнинг TCP, грабли |
| [docs/antizapret-ruleset.md](./docs/antizapret-ruleset.md) | самогенерация списков РКН |
| [docs/split-autovpn.md](./docs/split-autovpn.md) | динамический обход ТСПУ |
| [docs/split-autovpn-plan.md](./docs/split-autovpn-plan.md) | дизайн и бенч-обоснование autovpn |
| [docs/monitoring.md](./docs/monitoring.md) | Grafana, пробы, дашборды, логи |
| [docs/runbooks/](./docs/runbooks/) | SRE-ранбуки: диагностика шлюза без агента |
| [docs/latency-check.md](./docs/latency-check.md) | замер задержки домашней сети |
| [Расследования](./docs/investigations/) | [Зависания Valorant на dell-pc и Killer Network Service](./docs/investigations/2026-12-28-valorant-killer.md) |

## Быстрый старт

```bash
# применить конфиг на бокс (перед ним — task sops:encrypt при изменении секретов)
task nucbox:rebuild

# Все хуки и линтеры
task lint

# Go-утилиты: тесты, линт, формат
task tools:test
task tools:lint
task tools:fmt
```

Для `task lint` нужны Go, sqlc, Nix и один из двух инструментов — `prek`
или `pre-commit`. Если установлены оба, используется `prek`. Хуки могут
исправить файлы. В этом случае проверьте diff и повторите `task lint`.

CI: [GitHub Actions](./.github/workflows/ci.yml) — go test/vet/lint + nix
eval конфигурации на каждый push/PR.

## Доступ с control-plane

`ssh nucbox` — 192.168.2.1 (через Кинетик) или tailnet-адрес.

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

## Секреты

Всё в sops: правится руками `nixos/secrets/nucbox.raw.yaml`, затем
`task sops:encrypt` + `task nucbox:rebuild`. Ключи:

- `net.ppp-login` / `net.ppp-password` — PPPoE
- `vpn.vless-uri` — vless:// ссылка провайдера целиком
- `vpn/clash-api-secret` — clash_api sing-box для split-autovpn
- `monitoring/grafana-admin-password`, `monitoring/grafana-secret-key` — grafana

## Репозиторий

- `nixos/` — вся системная конфигурация: `modules/`, `hosts/nucbox/`,
  `secrets/`, flake
- `nixos/tools/` — Go-утилиты: make-singbox, ruleset, secrets, split-metrics,
  split-autovpn
- `docs/` — подробные доки по темам
