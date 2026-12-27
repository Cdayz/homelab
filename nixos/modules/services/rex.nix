{ pkgs, ... }:

{
  services.rex = {
    enable = true;
    tailscaleServe.enable = true;
  };

  # Без shell у юзера rex там nologin, и терминалы сессий умирают с
  # "This account is currently not available" - его и показывает клиент rex.
  users.users.rex.shell = pkgs.fish;
}
