# Проверка задержки домашней сети

Для всех DNS-серверов sing-box 1.14+ может вернуть запись в течение 60 с
после истечения TTL и обновить её в фоне. При смене IP клиент может
получить старый адрес. Первый запрос без записи в кэше ждёт ответа DNS.

После применения конфига на nucbox проверить маршруты. TCP и UDP по-прежнему
идут в split-vpn, контрольный ICMP — через ppp0.

```sh
# При NAT Home источник 192.168.2.2, без NAT подставить IP клиента.
ip route get 8.8.8.8 from 192.168.2.2 iif eno1 ipproto udp dport 443
ip route get 8.8.8.8 from 192.168.1.10 iif eno1 ipproto udp dport 443
ip route get 1.1.1.1 ipproto tcp dport 443
ip route get 1.1.1.1 ipproto icmp
```

## Сравнение с пробами Grafana

Задержки от ПК до роутеров сопоставляются с секундными пробами nucbox в
Grafana Explore. Доля неудачных проб за минуту и разброс времени успешных
ответов в мс для каждой цели вычисляются так

```promql
100 * (1 - avg_over_time(probe_success{job=~"blackbox-icmp-.*"}[1m]))
1000 * stddev_over_time((probe_duration_seconds{job=~"blackbox-icmp-.*"} and on(job,instance) (probe_success == 1))[1m:1s])
```

ICMP к этим двум адресам из LAN и с nucbox идёт через main.
ICMP может ограничиваться отдельно от игрового UDP. Сверять с графиками
Packet Loss и Network RTT в самой игре.

## Замер с ПК

На игровом ПК запустить в PowerShell перед игрой. Если известен IP
комнатного роутера, добавить его через параметр `-RoomRouter`.

```powershell
Get-NetAdapter | Format-Table Name, Status, LinkSpeed
.\scripts\match-ping.ps1 -Minutes 40 -RoomRouter 192.168.1.50
```

Скрипт опрашивает цели последовательно и пишет CSV построчно.
При тайм-аутах цикл может занять больше секунды
(Ctrl+C безопасен, время с таймзоной):

| Цель | Что измеряет |
| --- | --- |
| room-router, lan-router 192.168.1.1 | локальная цепочка ПК до комнатного роутера |
| nucbox 192.168.2.1 | линк Keenetic-nucbox |
| wan-cf 1.1.1.1, wan-google 8.8.8.8 | прямой ISP-канал (сравнивать с WAN-рядом Grafana) |
| riot-cdn, aws-cdn | TCP 443 до CDN-фронтов Riot (Cloudflare) и Epic (CloudFront) |
| ntp-eu ptbtime1.ptb.de, dns-eu 185.222.222.222 | UDP до внешних целей, маршрут проверить на шлюзе |

## Как читать результаты

- Если теряется уже первый хоп, проверить ПК, кабель, Wi-Fi и порты.
  Если первый хоп отвечает, а nucbox недоступен, проверить
  [линк Keenetic с nucbox](./runbooks/lan-offline.md).
- Если внешние цели недоступны только с ПК, проследить запрос и ответ
  на eno1 и ppp0. Одновременные потери с nucbox и ПК дают повод проверить
  общий внешний маршрут и доступность цели.
- Если зависает одна игра, сверить пробы с пакетами текущего матча.
  ICMP идёт в обход TUN, а TCP и UDP пробы открывают новые соединения.
  В [расследовании зависаний Valorant](./investigations/2026-12-28-valorant-killer.md)
  все 48 пингов прошли во время паузы игрового UDP длиной 12,8 с.
