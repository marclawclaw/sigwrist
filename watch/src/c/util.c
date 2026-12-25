#include "app.h"

Model g_model;

void utf8_copy(char *dst, const char *src, size_t size) {
  size_t n = 0;
  if (size == 0) {
    return;
  }
  while (src[n] && n < size - 1) {
    n++;
  }
  // Step back if the cut lands inside a multi-byte character
  if (src[n]) {
    while (n > 0 && ((uint8_t)src[n] & 0xC0) == 0x80) {
      n--;
    }
  }
  memcpy(dst, src, n);
  dst[n] = '\0';
}

void format_time(char *dst, size_t size, uint32_t at) {
  time_t t = (time_t)at, now = time(NULL);
  struct tm then = *localtime(&t);
  const struct tm *today = localtime(&now);
  if (then.tm_yday == today->tm_yday && then.tm_year == today->tm_year) {
    strftime(dst, size, clock_is_24h_style() ? "%H:%M" : "%l:%M", &then);
  } else if (now - t < 6 * 24 * 3600) {
    strftime(dst, size, "%a", &then);
  } else {
    strftime(dst, size, "%d.%m.", &then);
  }
}

// --- text ---

static int s_lang;
static const char *const s_strings[2][S_COUNT] = {
  {
    [S_LOADING] = "Loading…", [S_NO_PHONE] = "Can’t reach your phone", [S_OFFLINE] = "No connection to your bridge",
    [S_SIGNED_OUT] = "Please link Signal again at", [S_PAIR] = "Open the settings of Signal Pebble in the Pebble app. Or enter this at", [S_YOU] = "You", [S_SENDING] = "Sending…",
    [S_SENT] = "Sent", [S_NOT_SENT] = "Not sent\nSelect: try again", [S_NO_CHATS] = "No chats yet",
    [S_EMPTY] = "No messages", [S_FAVOURITES] = "Favourites", [S_RECENT] = "Recent", [S_NEW] = "New message",
    [S_WHO] = "Say a name", [S_SEARCHING] = "Searching…", [S_NOBODY] = "Nobody found\nSelect: try again", [S_CHOOSE] = "To whom?",
    [S_SPEAK] = "Speak", [S_TYPE] = "Type", [S_SEND] = "Send", [S_QUICK] = "Quick reply", [S_REPLY] = "Reply to this…", [S_SHOW_ORIGINAL] = "Show original",
    [S_ORIGINAL] = "Original", [S_GONE] = "The original is no longer there", [S_START] = "Select: speak your message",
    [S_PHOTO] = "Photo", [S_VIEW] = "View photo", [S_NO_PICTURE] = "Can’t show this photo", [S_SETUP] = "To get started, open the settings of Signal Pebble in the Pebble app",
  },
  {
    [S_LOADING] = "Lädt…", [S_NO_PHONE] = "Handy nicht erreichbar", [S_OFFLINE] = "Keine Verbindung zur Bridge",
    [S_SIGNED_OUT] = "Bitte Signal neu verknüpfen auf", [S_PAIR] = "Öffne in der Pebble-App die Einstellungen von Signal Pebble. Oder Code eingeben auf", [S_YOU] = "Du", [S_SENDING] = "Sendet…",
    [S_SENT] = "Gesendet", [S_NOT_SENT] = "Nicht gesendet\nMitte: nochmal", [S_NO_CHATS] = "Noch keine Chats",
    [S_EMPTY] = "Keine Nachrichten", [S_FAVOURITES] = "Favoriten", [S_RECENT] = "Zuletzt", [S_NEW] = "Neue Nachricht",
    [S_WHO] = "Namen sagen", [S_SEARCHING] = "Sucht…", [S_NOBODY] = "Niemand gefunden\nMitte: nochmal", [S_CHOOSE] = "An wen?",
    [S_SPEAK] = "Sprechen", [S_TYPE] = "Tippen", [S_SEND] = "Los", [S_QUICK] = "Schnellantwort", [S_REPLY] = "Antworten…", [S_SHOW_ORIGINAL] = "Original ansehen",
    [S_ORIGINAL] = "Original", [S_GONE] = "Das Original gibt es nicht mehr", [S_START] = "Mitte: Nachricht sprechen",
    [S_PHOTO] = "Foto", [S_VIEW] = "Foto ansehen", [S_NO_PICTURE] = "Foto geht hier nicht", [S_SETUP] = "Zum Einrichten öffne in der Pebble-App die Einstellungen von Signal Pebble",
  },
};

const char *str(StringId id) {
  return s_strings[s_lang][id];
}

void set_lang(int lang) {
  s_lang = lang == 1;
}

bool german(void) {
  return s_lang == 1;
}

// --- chat list kept on the watch, so the app never starts empty ---

#define CACHE_VERSION 1
#define KEY_HEADER 1
#define KEY_CHATS 10
#define PER_KEY 2
#define MAX_CACHED 20  // an app may keep 4 KB

typedef struct {
  uint8_t version, count, lang;
} CacheHeader;

typedef struct {
  int32_t id;
  uint32_t at;
  uint8_t flags;
  char name[NAME_LEN];
  char preview[PREVIEW_LEN];
} CachedChat;  // two fit into the 256 bytes of one key

void cache_load(void) {
  CacheHeader h;
  if (persist_read_data(KEY_HEADER, &h, sizeof(h)) != sizeof(h) || h.version != CACHE_VERSION) {
    s_lang = strncmp(i18n_get_system_locale(), "de", 2) == 0;
    return;
  }
  set_lang(h.lang);
  CachedChat part[PER_KEY];
  for (int i = 0; i < h.count && i < MAX_CHATS; i++) {
    if (i % PER_KEY == 0 && persist_read_data(KEY_CHATS + i / PER_KEY, part, sizeof(part)) != sizeof(part)) {
      return;
    }
    const CachedChat *from = &part[i % PER_KEY];
    Chat *to = &g_model.chats[i];
    to->id = from->id;
    to->at = from->at;
    to->flags = from->flags & ~FLAG_UNREAD;  // may have been read elsewhere since: no dots until the phone has answered
    utf8_copy(to->name, from->name, sizeof(to->name));
    utf8_copy(to->preview, from->preview, sizeof(to->preview));
    g_model.count = i + 1;
  }
}

void cache_save(void) {
  CachedChat part[PER_KEY];
  const int count = g_model.count < MAX_CACHED ? g_model.count : MAX_CACHED;
  for (int i = 0; i < count; i += PER_KEY) {
    memset(part, 0, sizeof(part));
    for (int j = 0; j < PER_KEY && i + j < count; j++) {
      const Chat *from = &g_model.chats[i + j];
      part[j].id = from->id;
      part[j].at = from->at;
      part[j].flags = from->flags;
      utf8_copy(part[j].name, from->name, sizeof(part[j].name));
      utf8_copy(part[j].preview, from->preview, sizeof(part[j].preview));
    }
    persist_write_data(KEY_CHATS + i / PER_KEY, part, sizeof(part));
  }
  const CacheHeader h = {.version = CACHE_VERSION, .count = count, .lang = s_lang};
  persist_write_data(KEY_HEADER, &h, sizeof(h));
}

// --- one tap or two ---

// A tap also lights the screen, so nothing is answered before the second one. Lists open a row by
// themselves after a tap, so they ask here whether it was one.

#if defined(PBL_TOUCH)
#define DOUBLE_MS 600
#define JUST_NOW_MS 250  // a list shows the row it was tapped on for a moment before it opens it

static GPoint s_touched_at;
static bool s_double;
static AppTimer *s_second, *s_recent;  // timers, as the clock may be set in between

static void prv_over(void *data) {
  *(AppTimer **)data = NULL;
}

static void prv_restart(AppTimer **timer, uint32_t ms) {
  if (*timer) {
    app_timer_cancel(*timer);
  }
  *timer = ms ? app_timer_register(ms, prv_over, timer) : NULL;
}

static void prv_touch(const TouchEvent *event, void *context) {
  const bool near = abs(event->x - s_touched_at.x) < 40 && abs(event->y - s_touched_at.y) < 40;
  prv_restart(&s_recent, JUST_NOW_MS);
  if (event->type == TouchEvent_Touchdown) {
    s_double = near && s_second;
    s_touched_at = GPoint(event->x, event->y);
    prv_restart(&s_second, DOUBLE_MS);
  } else if (!near) {
    s_double = false;  // dragged
    prv_restart(&s_second, 0);
  }
}

void touch_watch(bool on) {
  prv_restart(&s_second, 0);
  prv_restart(&s_recent, 0);
  s_double = false;
  if (on) {
    touch_service_subscribe(prv_touch, NULL);
  } else {
    touch_service_unsubscribe();
  }
}

bool touch_is_double(void) {
  return s_double;
}

bool touch_is_single(void) {
  return s_recent && !s_double;
}
#else
void touch_watch(bool on) {
}

bool touch_is_single(void) {
  return false;
}
#endif
