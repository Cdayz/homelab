# Проверка задержки домашней сети

Для всех DNS-серверов sing-box 1.14+ может вернуть запись в течение 60 с
после истечения TTL и обновить её в фоне. При смене IP клиент может
получить старый адрес. Первый запрос без записи в кэше ждёт ответа DNS.

После применения конфига на nucbox проверить маршруты. TCP и UDP по-прежнему
идут в split-vpn, контрольный ICMP — через ppp0.

```sh
ip route get 8.8.8.8 from 192.168.2.2 iif eno1 ipproto udp dport 443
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
