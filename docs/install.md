# Установка

KinoGo — это один исполняемый файл: веб-клиент встроен в него, рядом ничего класть не нужно. Кроме него понадобятся:

- **TorrServer** — через него идёт воспроизведение. Подойдёт уже работающий: клиент обращается к нему напрямую (сервер
  KinoGo берёт из него поток, только чтобы перекодировать звук для браузеров). Устройство в другом доме может
  пользоваться тамошним TorrServer.
- **Firefox и Xvfb** — браузер сервера на виртуальном экране. Проверки перед трекерами (Cloudflare у
  RuTracker, «Проверка браузера» у PornoLab) сервер проходит сам в Firefox, как человек: ставит галочку мышью,
  за 5–15 секунд. В нём же вы сами входите на сайты с «Я не робот» (TeamHD): кнопка «Войти в браузере».
  В Docker-образе всё это есть,
  установщик для Debian ставит из apt (amd64 и arm64). FlareSolverr больше не нужен: прежний установщик его
  удаляет. Свой Firefox можно указать в переменной `KINO_FIREFOX`.
- **ffmpeg** — необязательно. Нужен, чтобы браузеры играли фильмы со звуком AC3/DTS/TrueHD.

Нужна **мастер-база** (kinoapi): каталог, рейтинги, раздачи трекеров и дорожки сервер берёт из неё. Нужны её адрес
(`https://`) и ключ API этого сервера (`kino_live_…`, создаётся в kinoapi, «Управление ключами»). Ключи TMDB, Кинопоиска и других сайтов
серверу не нужны.

После установки откройте `http://<address>:9118` **из домашней сети**. Там создаётся первый администратор (имя и пароль)
и включается или выключается гостевой вход. Затем зайдите в «Настройки»: «Администрирование» → «Мастер-база» (адрес и ключ API —
см. [config.md](config.md#kinoapi--мастер-база)), TorrServer (его адрес), «Трекеры» (какие включить, учётные записи
закрытых), «Пользователи» (кто ещё смотрит — [users.md](users.md)).

> **Адрес TorrServer** должен быть доступен **устройствам, на которых вы смотрите**: ТВ-приставка берёт поток прямо из
> TorrServer. Укажите его адрес в домашней сети (`http://192.168.1.10:8090`), а не имя контейнера.

## Docker Compose

```sh
git clone https://github.com/shrikus/kino-go.git
cd kino-go/install
docker compose up -d
```

[`install/docker-compose.yml`](../install/docker-compose.yml) запускает KinoGo (порт 9118). Браузер для проверок
Cloudflare работает внутри контейнера KinoGo, отдельно ничего ставить не нужно. TorrServer в KinoGo не входит: используйте свой (уже
работающий или поставленный где угодно) и укажите его адрес в «Настройки» → TorrServer. Данные KinoGo (база и кеш) лежат в папке `data` рядом с `docker-compose.yml`: их видно, их легко сохранить, и обновление образа их не трогает. Права на папку контейнер выставит сам. Встроенный конфиг —
[`install/kino.docker.json`](../install/kino.docker.json). Свой конфиг подключается строкой
`./kino.json:/etc/kino/kino.json:ro` в разделе `volumes` (мастер-базу можно задать и там, в разделе `kinoapi`).

Образ: `ghcr.io/shrikus/kino-go` (amd64, arm64). Собрать его самому: `docker build -t kino-go .` в корне репозитория.

Обновление: `docker compose pull && docker compose up -d`.

## Proxmox VE (контейнер LXC)

На хосте Proxmox под root:

```sh
curl -fsSL https://raw.githubusercontent.com/shrikus/kino-go/main/install/pve-lxc.sh -o pve-lxc.sh
bash pve-lxc.sh            # или bash pve-lxc.sh 120  — с ID контейнера
```

Скрипт ([`install/pve-lxc.sh`](../install/pve-lxc.sh)) скачивает шаблон Debian 13, создаёт непривилегированный
контейнер (2 ядра, 2 ГБ памяти, 16 ГБ диска, DHCP) и ставит в него KinoGo через `install.sh`. Параметры задаются
переменными окружения: `KINO_HOSTNAME`, `KINO_STORAGE`, `KINO_BRIDGE`, `KINO_CORES`, `KINO_MEMORY`, `KINO_DISK`,
`KINO_IP=192.168.1.20/24,gw=192.168.1.1`.

TorrServer лучше держать в отдельном контейнере или на машине, где больше диска и памяти. Подробности — в его
документации.

## Debian / Ubuntu (виртуальная машина, контейнер, мини-ПК)

```sh
curl -fsSL https://raw.githubusercontent.com/shrikus/kino-go/main/install/install.sh | sudo bash
```

[`install/install.sh`](../install/install.sh) ставит ffmpeg, скачивает последний релиз под ваш процессор (amd64/arm64)
и кладёт его в `/opt/kino`. Ещё он создаёт пользователя `kino`, конфиг `/etc/kino/kino.json` (со случайным API-ключом)
и службу systemd `kino`. Повторный запуск обновляет KinoGo, конфиг и данные (`/var/lib/kino`) при этом сохраняются.
Нужная версия задаётся так: `KINO_VERSION=v0.1.0`.

Журнал: `journalctl -u kino -f`.

## Из исходников

Понадобятся Go 1.25+ и Node 22+.

```sh
git clone https://github.com/shrikus/kino-go.git && cd kino-go
./build.sh                                  # клиент, затем сервер с клиентом внутри: bin/kino
cp install/kino.example.json kino.json      # поправьте: data_dir, kinoapi
bin/kino serve -config kino.json
```

`./build.sh linux/amd64 linux/arm64` собирает сразу под другие системы (`bin/kino-linux-amd64`, `bin/kino-linux-arm64`).
Простой `go build` без собранного клиента тоже соберётся, но такой сервер при запуске скажет, что клиента в нём нет.

Разработка клиента: `cd client && KINO_SERVER=http://localhost:9118 npm run dev`. Это Vite с горячей перезагрузкой,
запросы к API уходят в запущенный KinoGo.

## За nginx (доступ снаружи)

KinoGo отличает «домашнюю сеть» (без пароля) от «внешнего мира» по адресу клиента. За обратным прокси он берёт адрес из
`X-Real-IP` / `X-Forwarded-For`, но **только** если запрос пришёл с домашнего адреса (то есть от самого прокси).
`X-Forwarded-For` читается справа: адресом клиента считается самый правый не домашний адрес — тот, что дописал сам
прокси; написанное клиентом левее не принимается, так что подделать «домашний» адрес снаружи нельзя. Поэтому прокси
должен передавать эти заголовки (`X-Forwarded-For` — дописывая, как `$proxy_add_x_forwarded_for`):

```nginx
server {
    listen 443 ssl http2;
    server_name kino.example.com;
    client_max_body_size 64m;     # загрузки больше 1 МБ (файл станций радио и т. п.)
    location / {
        proxy_pass http://192.168.1.20:9118;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 1h;    # preload and streams take long
    }
}
```

Не открывайте порт 9118 наружу напрямую — только через прокси с TLS. Опубликованный наружу порт Docker
(`ports: - "9118:9118"`) особенно опасен: запрос снаружи может прийти через `docker-proxy` (так часто бывает с IPv6),
и KinoGo увидит адрес Docker-сети — домашний, то есть впустит без пароля как владельца. Публикуйте порт только на
`127.0.0.1` или домашний адрес (`"192.168.1.20:9118:9118"`) либо ставьте KinoGo в одну Docker-сеть с прокси без
публикации порта.

Дома без пароля пускает только по собственному имени сервера (IP-адрес, `kino`, `*.local`, `public_url` и т. п., см.
[users.md](users.md#вход)). Если дома вы открываете KinoGo по своему домену, добавьте его в Администрирование →
Пользователи → «Адреса сервера».

Прокси должен передавать настоящее имя сайта: `proxy_set_header Host $host;` (как в примере выше). Без этой строки
nginx подставляет адрес сервера KinoGo, и проверка имени теряет смысл. Изменения без пароля (дома) KinoGo принимает
только со страниц своего же имени — по заголовку `Origin`, который браузер ставит сам.

## Приложение для Android TV

Приложение для ТВ-приставок (Zidoo, Shield и других), телефонов и планшетов открывает веб-клиент KinoGo и передаёт
видео штатному плееру устройства. Скачайте `kinogo.apk` из релизов или соберите сами — см. [android.md](android.md).
