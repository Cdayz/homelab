# Шпаргалка команд

```sh
tcpdump -ni eno1 port 22 -c 20                   # ловим приход SYN'ов
tcpdump -ni eno1 host 192.168.2.2 and port 443   # за NAT виден общий адрес
tcpdump -ni eno1 host 192.168.1.10 and port 443  # без NAT подставь IP клиента
conntrack -L -p tcp --dport 2222                 # соединения в NAT
ss -tlnp                                         # слушатели
sudo iptables -L FORWARD -v -n --line-numbers    # счётчики дропов
sudo iptables -t nat -S PREROUTING               # DNAT-правила
mtr -n -c 50 api.z.ai                            # путь и потери
```

Счётчики iptables обнуляются при reload файрвола - снимай дельту до/после
проблемной попытки, а не абсолютные числа.

Сценарии по симптомам - [первые пять минут](first-five-minutes.md).
