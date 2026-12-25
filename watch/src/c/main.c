#include "app.h"

// How long a message that opened the app by itself stays before the watchface returns
#define IDLE_MS 30000
// And how long the app stays open when somebody opened it and then forgot about it
#define FORGOTTEN_MS (5 * 60 * 1000)
// The phone stops working for the app as soon as it closes, so let it finish what was read
#define FAREWELL_MS 1500

static bool s_by_message;        // opened by the phone, closes again by itself
static Conversation s_waiting;   // arrived while the wearer was replying to something else
static AppTimer *s_idle;
static AppTimer *s_patience;
static AppTimer *s_farewell;

bool opened_by_message(void) {
  return s_by_message;
}

bool message_waiting(void) {
  return s_waiting.id != -1;
}

static bool prv_busy(void);

static void prv_leave(void *data) {
  s_farewell = NULL;
  window_stack_pop_all(true);
}

void leave(void) {
  if (comm_reading() && !s_farewell) {
    s_farewell = app_timer_register(FAREWELL_MS, prv_leave, NULL);
    return;
  }
  if (s_farewell) {
    app_timer_cancel(s_farewell);  // Back again: at once
  }
  prv_leave(NULL);
}

void on_read(void) {
  if (s_farewell) {
    leave();
  }
}

static void prv_idle(void *data) {
  s_idle = NULL;
  if (!prv_busy() || photo_window_open() || original_window_open() || reply_typing_forgotten()) {
    leave();
  } else {
    s_idle = app_timer_register(IDLE_MS, prv_idle, NULL);  // busy replying
  }
}

static void prv_restart_idle(void) {
  if (s_idle) {
    app_timer_cancel(s_idle);
  }
  s_idle = app_timer_register(s_by_message ? IDLE_MS : FORGOTTEN_MS, prv_idle, NULL);
}

void activity(void) {
  prv_restart_idle();
}

void stay(void) {
  s_by_message = false;
  prv_restart_idle();
}

static void prv_alert(void) {
  if (!quiet_time_is_active()) {
    if (look_vibe()) {
      vibes_short_pulse();
    }
    light_enable_interaction();
  }
}

static void prv_present(const Conversation *c) {
  const bool incoming = c->flags & FLAG_INCOMING;
  notice_hide();
  chat_window_show(c);
  if (incoming) {
    comm_command(CMD_SHOWN, c->id);
    prv_restart_idle();
  }
}

// The wearer is in the middle of something: picking a reply, dictating or sending
static bool prv_busy(void) {
  return reply_dictating() || find_busy() || (!chat_window_on_top() && !notice_on_top() && chat_window_chat() != -1);
}

void on_conversation(const Conversation *c) {
  if (c->flags & FLAG_INCOMING) {
    if (!(c->flags & FLAG_QUIET)) {
      prv_alert();
    }
    if (prv_busy()) {
      s_waiting = *c;
      return;
    }
    prv_present(c);
  } else if (c->id == chat_window_chat() && c->id != s_waiting.id) {
    chat_window_show(c);
  }
}

static void prv_focus(bool in_focus) {
  // Back from dictation or a notification
  if (in_focus) {
    prv_restart_idle();
    on_chat_visible();
  }
}

static void prv_present_waiting(void *data) {
  if (s_waiting.id != -1 && !prv_busy()) {
    prv_present(&s_waiting);
    s_waiting.id = -1;
  }
}

void on_chat_visible(void) {
  if (s_waiting.id != -1) {
    app_timer_register(50, prv_present_waiting, NULL);  // not while windows are changing
  }
}

void on_status(Status status, const char *text) {
  g_model.status = status;
  switch (status) {
    case STATUS_OK:
      notice_hide();
      break;
    case STATUS_SIGNED_OUT:
      stay();
      chat_window_close();
      if (text[0]) {
        notice_show(str(S_SIGNED_OUT), text, false);
      } else {
        notice_show("Signal Pebble", str(S_SETUP), false);
      }
      break;
    case STATUS_OFFLINE:
      chat_window_note(str(S_OFFLINE));
      break;
    default:
      break;
  }
  if (s_patience) {
    app_timer_cancel(s_patience);
    s_patience = NULL;
  }
  list_window_reload();
}

void on_pair(const char *code, const char *address) {
  char title[8], text[160];
  snprintf(title, sizeof(title), "%.3s %s", code, strlen(code) > 3 ? code + 3 : "");
  snprintf(text, sizeof(text), "%s %s", str(S_PAIR), address);
  stay();
  chat_window_close();
  g_model.count = 0;
  g_model.status = STATUS_LOADING;
  notice_show(title, text, true);
  list_window_reload();
}

void on_chats(void) {
  if (chat_window_on_top() && chat_window_chat() == -1) {
    chat_window_close();  // nothing new after all: show the list
  }
  list_window_reload();
}

void on_look(void) {
  list_window_look();
  notice_look();
  chat_window_look();
}

void on_sent(int32_t op, bool ok) {
  reply_done(op, ok);
}

void on_send_failed(Command cmd) {
  if (cmd == CMD_SEND || cmd == CMD_REACT) {
    reply_unreachable();
  } else if (cmd == CMD_FIND) {
    find_unreachable();
  } else if (cmd == CMD_CHAT) {
    chat_window_note(str(S_NO_PHONE));
  } else if (cmd == CMD_PICTURE) {
    picture_unreachable();
  } else if (cmd == CMD_ORIGINAL) {
    original_unreachable();
  } else if (cmd == CMD_READ) {
    on_read();
  }
}

static void prv_no_answer(void *data) {
  s_patience = NULL;
  if (g_model.status == STATUS_LOADING) {
    g_model.status = STATUS_OFFLINE;
    chat_window_note(str(S_NO_PHONE));
    list_window_reload();
  }
}

int main(void) {
  srand(time(NULL));
  s_waiting.id = -1;
  s_by_message = launch_reason() == APP_LAUNCH_PHONE;
  g_model.status = STATUS_LOADING;
  cache_load();
  look_load();
#if defined(PBL_TOUCH)
  app_touch_navigation_enable(true);  // lists: tap to open, swipe right to go back
#endif
  comm_init();
  list_window_push();
  if (s_by_message) {
    chat_window_open(-1, "Signal Pebble");
  }
  prv_restart_idle();
  s_patience = app_timer_register(15000, prv_no_answer, NULL);
  app_focus_service_subscribe_handlers((AppFocusHandlers){.did_focus = prv_focus});

  app_event_loop();

  cache_save();
  reply_deinit();
  find_deinit();
  comm_deinit();
  return 0;
}
