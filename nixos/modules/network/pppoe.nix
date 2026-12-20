{ config, ... }:

{
  services.pppd = {
    enable = true;
    peers.isp = {
      config = ''
        plugin pppoe.so
        nic-enp3s0
        file /run/secrets/rendered/ppp-isp-user
        noauth
        persist
        maxfail 0
        holdoff 10
        defaultroute
        noipdefault
        noipv6
        hide-password
        lcp-echo-interval 30
        lcp-echo-failure 3
        unit 0
      '';
    };
  };

  # PPPoE целиком в sops: логин рендерится template'ом в опцию user,
  # пара логин+пароль — в /etc/ppp/{pap,chap}-secrets (формат chap-secrets)
  sops.secrets."net/ppp-login" = { };
  sops.secrets."net/ppp-password" = { };

  sops.templates."ppp-isp-user" = {
    content = "user \"${config.sops.placeholder."net/ppp-login"}\"";
    restartUnits = [ "pppd-isp.service" ];
  };

  sops.templates."ppp-isp-chap" = {
    path = "/etc/ppp/chap-secrets";
    content = ''"${config.sops.placeholder."net/ppp-login"}" * "${config.sops.placeholder."net/ppp-password"}"'';
    restartUnits = [ "pppd-isp.service" ];
  };

  sops.templates."ppp-isp-pap" = {
    path = "/etc/ppp/pap-secrets";
    content = ''"${config.sops.placeholder."net/ppp-login"}" * "${config.sops.placeholder."net/ppp-password"}"'';
    restartUnits = [ "pppd-isp.service" ];
  };
}
