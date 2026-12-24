# Модули

Ядро KinoGo (`core/`) почти пустое: конфиг, журнал, хранилище (SQLite), кеш, HTTP, фоновые задачи, вход. Всё остальное —
модули в `modules/`: мастер-база (`kinoapi`, её HTTP-клиент — `kinoapi/api`), каталог (`kinodb`, из API мастер-базы),
подборки TMDB через мастер-базу и картинки, которые сервер качает сам (`tmdb`), трекеры (`trackers`), оценка раздач
(`rank`), «Смотреть» (`watch`), TorrServer (`torrserver`), аренда TorrServer пользователям (`rent`), ТВ (`iptv`),
`radio`, `reactions`, веб-клиент (`web`). Модуль собирается вместе с программой и регистрирует себя сам.

## Модуль

```go
package mymodule

import (
	"context"
	"net/http"

	"kino-go/core"
)

func init() { core.Register("mymodule", func() core.Module { return &Module{} }) }

type Config struct {
	Greeting string `json:"greeting"`
}

type Module struct{ cfg Config }

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "mymodule", Name: "My module", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil { // the config's modules.mymodule section
		return err
	}
	h.HTTP().HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) { // -> /m/mymodule/hello
		core.WriteJSON(w, 200, map[string]string{"hello": m.cfg.Greeting})
	})
	return nil
}
```

Собранный модуль сразу включён, его раздел в конфиге необязателен: `"modules": {"mymodule": {"greeting": "hi"}}`.
`"enabled": false` в этом разделе выключает модуль. Ошибка в `Init` выключает только этот модуль, сервер работает дальше.

Что даёт `core.Host`:

| | |
|---|---|
| `Config(&v)` | раздел модуля в конфиге |
| `Log()` | журнал с пометкой модуля |
| `HTTP()` | адреса под `/m/<id>/…` (`HandleRoot…` — от корня, для совместимых API) |
| `Store()` | часть SQLite для модуля: таблицы `<id>_*`, пары «ключ — значение» (`KV`, `SetKV`), папка для файлов |
| `Cache(name)` | кеш со сроками: свежее / устаревшее с обновлением в фоне / запас на случай сбоя / запомненная ошибка |
| `Sources()` | список источников: модуль добавляет свой (`Search`), «Смотреть» спрашивает все |
| `Jobs()` | фоновые задачи по расписанию |

Адреса под `/m/…` закрыты входом (сессия или домашняя сеть), сам модуль доступ не проверяет. С каждым запросом приходит
его пользователь: `core.ViewerOf(ctx)` даёт имя и говорит, администратор это, гость или детский профиль (и его возраст).
По нему модуль хранит своё для каждого пользователя и ограничивает то, что показывает. У фоновой работы пользователя
нет, она идёт от имени владельца (`core.Owner()`). `core.OnUserRemoved` и `core.OnUserRenamed` позволяют модулю удалить
или перенести то, что он хранит для пользователя.

Общее для всех (терпение трекера, ffmpeg, потоки, память) один зритель не должен занять целиком. `modules/limit` считает
по пользователю, а для гостя по адресу (`limit.Who(r)`): `limit.Rate` — как часто, `limit.Slots` — сколько сразу.
Администраторов ограничения частоты в основном не касаются.

## Миграции

База модуля меняется пронумерованными шагами (`core.Migrate`, core/migrate.go). Каждый выполняется один раз, по порядку,
в своей транзакции (`NoTx: true` — для шага, которому нужен PRAGMA вне транзакции), и записывается в таблицу
`migrations` той же базы (`GET /api/migrations`, для администраторов). Шаг с ошибкой откатывается, следующие за ним ждут.

```go
var migrations = []core.Migration{
	{Version: 1, Name: "the items table", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS mymodule_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`)
		return err
	}},
	{Version: 2, Name: "an item's note", Up: func(ctx context.Context, q core.Execer) error {
		return core.AddColumn(ctx, q, "mymodule_items", "note", "TEXT NOT NULL DEFAULT ''")
	}},
}

// in Init: core.Migrate(ctx, h.Store().DB, "kino.db", "mymodule", migrations, h.Log())
```

Выпущенный шаг не меняют и не перенумеровывают: новое изменение — новый шаг. Пишите шаг так, чтобы он ничего не делал,
если изменение уже есть (`IF NOT EXISTS`, `core.AddColumn`): базу, которую старый KinoGo изменил ещё до учёта шагов, он
тогда только отметит.

## Мастер-база

Мастер-база — это KinoM API, https://api.kinom.net (в коде и конфиге — `kinoapi`; для владельцев серверов —
[database.md](database.md)). KinoGo читает её через API (`modules/kinoapi`, `kinoapi/api`) и копии каталога не держит.
Ответы лежат в кеше (раздел `kinoapi`; сроки `api.Card`, `api.Short` и `api.Schedule`, у подборок TMDB — `policy` в
модуле `tmdb`), найденные поиском раздачи — в местном индексе, прочитанные дорожки — в таблицах `torrserver_*`.

- **Только с ключом.** Сервер ходит со своим ключом API (`kino_live_…`, создаётся на сайте базы; `X-API-Key`). Обычный
  ключ с подпиской только читает: 403 на `submit_*` — не ошибка, то, что сервер хотел передать, отбрасывается. Ключ,
  который администратор базы отметил как «Свой сервер», ещё и пишет. Задаётся в «Настройки» → «Администрирование» →
  «Мастер-база» или в разделе `kinoapi` конфига.
- **Мало запросов.** У ключа есть лимит в секунду (обычно 8). `kinoapi/api/pace.go` узнаёт его из ответов и соблюдает,
  а после 429 спрашивает снова. `kinoapi/api/batch.go` собирает GET-запросы одного момента (10 мс) в один
  `POST /api/v1/kinogo/batch`, до 20 штук, и отдаёт каждый ответ, как только пришла его строка. Новый вид адресов
  добавляют там в `batched`, когда база начнёт принимать его в пачке. `kinoapi/search.go` делает то же для поиска по трекерам
  (`rel_search_many`). Поддельной базе в тестах пачки разбирает `apitest.Batch`. Обходного пути для базы без этих
  методов нет.
- **Каталог** (`kinodb`): `/titles/by/{tmdb|kinopoisk}/…` с людьми, сезонами и сериями, метки заставок,
  `/titles/search`, `/people`, `/releases/calendar`, `/tv/{id}/schedule`. Всё это раскладывается в формы клиента
  (`kinodb.Card`, `TitlePage`). Фильм у клиента идёт под id TMDB или под «kp-<id>», если его знает только Кинопоиск.
- **Подборки TMDB** (`tmdb`): через мастер-базу, `/api/v1/kinogo/tmdb/<путь>` (ключ TMDB её, не наш;
  `tmdb.SetMaster(api.TMDB)`).
- **Рейтинги и данные Кинопоиска** (`/m/ratings/…`, `kinoapi/ratings.go`): рейтинги, факты, люди и подборки Кинопоиска
  из мастер-базы; трейлеры Кинопоиска с русской озвучкой идут через этот сервер.
- **Раздачи и дорожки:** методы базы для KinoGo, `/api/v1/kinogo/rpc/<метод>` — `rel_search_many`, `rel_counts`,
  `rel_unprobed`, `probes_get`, `probes_counts`. С отмеченным ключом сервер передаёт обратно прочитанные дорожки
  (`submit_probe`), живое число сидов (`submit_seeds`) и раздачи, найденные живым поиском (`submit_releases`).

## Фоновая работа

Каталоги сайтов KinoGo не обходит: это бережно делает мастер-база, одна за всех. Здесь остаются задачи
(`h.Jobs().Every`):

- **Обход дорожек** (`probewalk.go` в torrserver, выключен, пока его не включит администратор): раздачи открытых
  трекеров, дорожек которых в мастер-базе ещё нет (`rel_unprobed`), начиная с самых раздаваемых, читаются через
  TorrServer владельца. Прочитанное тоже передаётся в базу (`submit_probe`). Администратор задаёт часы работы, число
  раздач в час и трафик в сутки.
- **Метки заставок заранее:** для сезонов, к которым зритель подошёл, метки спрашиваются у базы наперёд
  (`/m/kinodb/markers/warm`).
- Уборка: счётчики для «Состояния», сжатие баз, удаление из индекса того, что не видео, обновление IPTV.

## Источник для «Смотреть»

Онлайн-балансер или ещё один трекер — это `source.Source` (`core/source`): `ID`, `Name`, `Kind`, `Tags`,
`Search(ctx, Query) ([]Item, error)`. Модуль добавляет его в `Init`: `h.Sources().Add(src)`. Раздачи с пометкой `adult`
в общий поиск не попадают.

## Свой модуль, не трогая общий код

1. Положите модуль в `modules/<имя>/` (например, клон своего репозитория).
2. Подключите его файлом `cmd/kino/local_<имя>.go`, git его не замечает:

   ```go
   package main

   import _ "kino-go/modules/<name>"
   ```

3. `go build ./cmd/kino`.

## Клиент

Веб-клиент (`client/`) — это Preact и TypeScript. Экраны — в `client/src/screens/`, обращения к серверу — в
`client/src/api.ts`, управление с пульта — в `client/src/nav.ts` (на элементы с `data-f` стрелки переводят фокус, ряды с
`data-line` помнят своё место). Новый пункт меню добавляют в `client/src/main.tsx` (`menu`) и `router.ts` (`Route`).
Тексты интерфейса — на русском.
