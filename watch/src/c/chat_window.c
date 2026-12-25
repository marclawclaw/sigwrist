#include "app.h"

// One conversation. One message is always selected, at first the newest. Up and Down go from message to
// message, and through the text of a long one. Select shows what can be done with it. Held, it
// listens at once, for a message to the chat. Down on the newest goes to the list.
//
// The chat goes by whole screens, and every message that fits on one is seen whole and always in the same place.
// A longer one has screens of its own, with dots where it goes on. On a round screen the lines follow the edge.
//
// The selected message has a frame and a tint behind its name, and the same letters as the others, so that it fits
// wherever they do. Its text stays on the background, for the
// contrast. Frames and names have one colour for the messages of others and a very different one for the wearer's own.

#define LEFT 7
#define SIDE (BIG ? 24 : 19)  // what the buttons do, next to them on a rectangular screen
#define NUB 8                 // the same for Select on a round one
#define GAP (BIG ? 13 : 9)
#define PAD (GAP / 2 - 1)     // the frame of the selected message is this far around it
#define LINE (BIG ? 2 : 1)    // its width
#define EDGE (PAD + 1)        // between a screen's end and the frame of a message
#define CUT (BIG ? 14 : 10)   // for the dots where a long message goes on, at the end of one screen and the beginning of the next

static Window *s_window;
static Layer *s_frame;         // header and what the buttons do
static Layer *s_view;          // not a ScrollLayer: on a touchscreen that takes every touch for itself
static Layer *s_content;
static Conversation s_chat;
static char s_note[64];        // shown instead of messages
static bool s_loaded;
static bool s_unread;
static AppTimer *s_picture_timer;
static Animation *s_moving;
static int16_t s_tops[MAX_MESSAGES], s_heights[MAX_MESSAGES];
static bool s_long[MAX_MESSAGES];      // goes on over more than one screen
static bool s_fit[MAX_MESSAGES];       // fits on a screen of its own
#if !defined(PBL_ROUND)
static int16_t s_alone[MAX_MESSAGES];  // the height of those: here it doesn't depend on the place
#endif
// The messages are in groups that follow each other without a gap. Each group begins on a new screen.
static uint8_t s_group[MAX_MESSAGES];  // of each message
static uint8_t s_groups;
static uint8_t s_from[MAX_MESSAGES];   // of each group: its first message, its first screen, how many, and where its first message begins
static uint8_t s_page[MAX_MESSAGES], s_pages[MAX_MESSAGES];
static int16_t s_offset[MAX_MESSAGES];
#if defined(PBL_COLOR)
static GBitmap *s_tint[2];     // for others and for the wearer: a lighter shade than the display has: every other pixel is the background
#endif
static int s_selected;
static int16_t s_target;       // where the view is or is scrolling to: always the beginning of a screen
static int16_t s_max;
static int16_t s_drawn;        // where the content was when it was last drawn
static bool s_cut_now;         // lines of a long message leave room for the dots
static bool s_long_now;        // what was just laid out goes on over the end of a screen
static time_t s_shown_s;
static uint16_t s_shown_ms;

static bool prv_newest(void) {
  return s_selected == s_chat.count - 1;
}

static int16_t prv_bottom(int i) {
  return s_tops[i] + s_heights[i];
}

static int prv_last_of(int g) {
  return g + 1 < s_groups ? s_from[g + 1] - 1 : s_chat.count - 1;
}

// The screens a message is on, from the top of the content
static int16_t prv_first_screen(int i) {
  return s_tops[i] / VIEW_H * VIEW_H;
}

static int16_t prv_last_screen(int i) {
  return (prv_bottom(i) - 1) / VIEW_H * VIEW_H;
}

// The selected message goes on above or below the screen
static bool prv_more_above(void) {
  return s_chat.count && prv_first_screen(s_selected) < s_target;
}

static bool prv_more_below(void) {
  return s_chat.count && prv_last_screen(s_selected) > s_target;
}

// --- layout ---
//
// The messages follow each other from screen to screen. One that fits on a screen is never cut: if it would be,
// it begins a new screen, whichever message is selected. That is decided from the newest message back, so that
// the screen seen first is full. Only a message that is too long for any screen goes on over the end of one,
// and its lines leave room for dots there. So every message that fits is seen whole and in one place only.

static int16_t prv_head_h(void) {
  return look()->small_h + 2;
}

// For things on the side of the buttons: x as if that was the right
static int16_t prv_side(int16_t x) {
  return look_left() ? PBL_DISPLAY_WIDTH - 1 - x : x;
}

// A picture goes between the name and the text.
static int16_t prv_picture_h(int i) {
  return s_chat.messages[i].pic_h ? s_chat.messages[i].pic_h + 6 : 0;
}

static GRect prv_text_box(int16_t y, int16_t h) {
  return PBL_IF_ROUND_ELSE(GRect(0, y, PBL_DISPLAY_WIDTH, h),
                           GRect(look_left() ? SIDE + 3 : LEFT, y, PBL_DISPLAY_WIDTH - LEFT - SIDE - 3, h));
}

// For text that is laid out line by line. A line that would cross the end of a screen goes onto the next.
static GRect prv_line(int16_t y, int16_t h) {
  const int16_t room = VIEW_H - (s_cut_now ? CUT : 0);
  if (y % VIEW_H + h * 6 / 5 > room) {  // letters hang a bit below their line
    y += VIEW_H - y % VIEW_H + (s_cut_now ? CUT : 0);
    s_long_now = true;
  }
#if defined(PBL_ROUND)
  // As the system does it: to the edge of a circle that is smaller by FLOW
  const int16_t inset = round_inset_in(FLOW, HEAD_H + y % VIEW_H, HEAD_H + y % VIEW_H + h);
  return GRect(inset, y, PBL_DISPLAY_WIDTH - 2 * inset, h);
#else
  return prv_text_box(y, h);
#endif
}

static RichLine prv_lines_of(int i) {
  s_cut_now = s_long[i];
  return prv_line;
}

// How tall a message is at this place. s_long_now tells if it needs more than one screen.
static int16_t prv_height(int i, int16_t y) {
  const int16_t before = prv_head_h() + prv_picture_h(i);
  const char *text = message_text(&s_chat, i);
  s_cut_now = false;
  s_long_now = false;
  if (!text[0] && s_chat.messages[i].pic_h) {
    s_long_now = y % VIEW_H + before + EDGE > VIEW_H;  // a picture alone always fits on a screen, but not everywhere on one
    return before;
  }
  const int16_t line_h = look()->text_h;
  const char *font = look()->text;
  int16_t h = before + rich_height(text, font, line_h, y + before, prv_line) + line_h / 5;
  if (s_long_now || y % VIEW_H + h + EDGE > VIEW_H) {
    s_cut_now = true;
    h = before + rich_height(text, font, line_h, y + before, prv_line) + line_h / 5;
    s_long_now = true;
  }
  s_cut_now = false;
  return h;
}

// s_long_now tells if it goes on over the end of a screen here
static int16_t prv_size(int i, int16_t y) {
#if !defined(PBL_ROUND)
  if (s_fit[i]) {
    s_long_now = y % VIEW_H + s_alone[i] + EDGE > VIEW_H;
    return s_alone[i];
  }
#endif
  return prv_height(i, y);  // on a round screen the lines follow the edge, so it depends on the place
}

#define NO_ROOM 30000

// Lays out the messages a to b one below the other from y on, and returns where the last ends, or NO_ROOM if one
// that fits on a screen would be cut. With keep it stays like that.
static int16_t prv_stack(int a, int b, int16_t y, bool keep) {
  for (int i = a; i <= b; i++) {
    // A long one begins only where its name and a few lines can be seen
    const int16_t least = prv_head_h() + prv_picture_h(i) + 2 * look()->text_h + CUT + EDGE;
    if (!keep && !s_fit[i] && i > a && VIEW_H - y % VIEW_H < least) {
      return NO_ROOM;
    }
    const int16_t h = prv_size(i, y);
    if (keep) {
      s_tops[i] = y;
      s_heights[i] = h;
      s_long[i] = !s_fit[i];
    } else if (s_fit[i] && s_long_now) {
      return NO_ROOM;
    }
    y += h + GAP;
  }
  return y - GAP;
}

// Lays out a group on its screens
static void prv_place_group(int g) {
  const int16_t start = s_page[g] * VIEW_H;
  const int16_t end = prv_stack(s_from[g], prv_last_of(g), start + s_offset[g], true);
  const int16_t pages = (end + EDGE - start + VIEW_H - 1) / VIEW_H;
  s_pages[g] = pages < 1 ? 1 : pages;
}

// Every group follows the one before on the next screen
static void prv_paginate(void) {
  int page = 0;
  for (int g = 0; g < s_groups; g++) {
    if (s_page[g] != page) {
      const int16_t by = (page - s_page[g]) * VIEW_H;  // the lines only depend on the place on a screen
      for (int i = s_from[g]; i <= prv_last_of(g); i++) {
        s_tops[i] += by;
      }
      s_page[g] = page;
    }
    page += s_pages[g];
  }
  s_max = page > 0 ? (page - 1) * VIEW_H : 0;
}

static void prv_layout(void) {
  s_groups = 0;
  s_max = 0;
  const int n = s_chat.count;
  for (int i = 0; i < n; i++) {
    const int16_t h __attribute__((unused)) = prv_height(i, EDGE);
    s_fit[i] = !s_long_now;
#if !defined(PBL_ROUND)
    s_alone[i] = h;
#endif
  }
  // From the newest back, so that the screen that is seen first is full
  uint8_t from[MAX_MESSAGES];
  for (int b = n - 1; b >= 0;) {
    int a = b;
    while (a > 0 && prv_stack(a - 1, b, EDGE, false) < NO_ROOM) {
      a--;
    }
    from[s_groups++] = a;
    b = a - 1;
  }
  for (int g = 0; g < s_groups; g++) {
    s_from[g] = from[s_groups - 1 - g];
  }
  for (int g = 0; g < s_groups; g++) {
    const int a = s_from[g], b = prv_last_of(g);
    for (int i = a; i <= b; i++) {
      s_group[i] = g;
    }
    s_offset[g] = EDGE;
#if defined(PBL_ROUND)
    // In the middle of the screen, where it is wide. Further down the lines can get shorter, then not.
    const int16_t lowest = prv_stack(a, b, EDGE, false);
    if (lowest + EDGE < VIEW_H) {
      const int16_t middle = EDGE + (VIEW_H - EDGE - lowest) / 2;
      if (prv_stack(a, b, middle, false) + EDGE <= VIEW_H) {
        s_offset[g] = middle;
      }
    }
#endif
    s_page[g] = 0;
  }
  for (int g = 0; g < s_groups; g++) {
    prv_place_group(g);
  }
  prv_paginate();  // all were laid out on the first screen
}

static void prv_moved(Animation *animation, bool finished, void *context) {
  if (animation == s_moving) {
    s_moving = NULL;
    layer_mark_dirty(s_content);
  }
}

static void prv_move(int16_t y, bool animated) {
  if (s_moving) {
    animation_unschedule(s_moving);
    s_moving = NULL;
  }
  GRect frame = layer_get_frame(s_content);
  if (frame.origin.y == -y) {
    return;
  }
  frame.origin.y = -y;
  PropertyAnimation *move = animated ? property_animation_create_layer_frame(s_content, NULL, &frame) : NULL;
  if (!move) {
    layer_set_frame(s_content, frame);
    return;
  }
  s_moving = property_animation_get_animation(move);
  animation_set_duration(s_moving, 180);
  animation_set_curve(s_moving, AnimationCurveEaseOut);
  animation_set_handlers(s_moving, (AnimationHandlers){.stopped = prv_moved}, NULL);
  animation_schedule(s_moving);
}

bool chat_window_sees(int32_t message) {
  for (int i = 0; s_window && i < s_chat.count; i++) {
    if (s_chat.messages[i].id == message) {
      const int16_t top = s_tops[i] + prv_head_h();
      return top < s_target + VIEW_H && top + prv_picture_h(i) > s_target;
    }
  }
  return false;
}

static void prv_fetch_pictures(void *data) {
  s_picture_timer = NULL;
  for (int i = s_chat.count - 1; i >= 0; i--) {
    const Message *m = &s_chat.messages[i];
    if (m->pic_h && chat_window_sees(m->id)) {
      picture_want(s_chat.id, m->id, m->pic_w, m->pic_h);
    }
  }
}

// Not while somebody is only passing by
static void prv_pictures_soon(void) {
  if (s_picture_timer) {
    app_timer_reschedule(s_picture_timer, 300);
  } else {
    s_picture_timer = app_timer_register(300, prv_fetch_pictures, NULL);
  }
}

void chat_window_picture(void) {
  if (s_window && window_is_loaded(s_window)) {
    layer_mark_dirty(s_content);
    prv_pictures_soon();
  }
}

// To the screen that y is on
static void prv_scroll_to(int16_t y, bool animated) {
  y = y < 0 ? 0 : y > s_max ? s_max : y;
  s_target = y / VIEW_H * VIEW_H;
  prv_move(s_target, animated);
  layer_mark_dirty(s_frame);
  layer_mark_dirty(s_content);
  prv_pictures_soon();
}

// Stays where it is if the selected message is there, else goes to its first screen, or its last one when coming from below
static void prv_show_selected(bool from_below, bool animated) {
  if (!s_chat.count) {
    prv_scroll_to(0, false);
    return;
  }
  const int16_t first = prv_first_screen(s_selected), last = prv_last_screen(s_selected);
  prv_scroll_to(s_target >= first && s_target <= last ? s_target : from_below ? last : first, animated);
}

// Selects another message. It stays where it is, as all messages have the same letters.
static void prv_choose(int i) {
  s_selected = i;
  layer_mark_dirty(s_content);
  layer_mark_dirty(s_frame);
}

static void prv_relayout(void) {
  prv_layout();
  s_target = s_target < 0 ? 0 : s_target > s_max ? s_max : s_target / VIEW_H * VIEW_H;
  prv_move(s_target, false);
  layer_set_frame(s_content, GRect(0, -s_target, PBL_DISPLAY_WIDTH, s_max + VIEW_H));
}

// --- drawing ---

static void prv_icon_mic(GContext *ctx, GPoint c, int u) {
  graphics_fill_rect(ctx, GRect(c.x - u / 2, c.y - u - 2, u + 1, u + u / 2), u / 2, GCornersAll);
  graphics_draw_arc(ctx, GRect(c.x - u, c.y - u, 2 * u + 1, 2 * u - 1), GOvalScaleModeFitCircle, DEG_TO_TRIGANGLE(95),
                    DEG_TO_TRIGANGLE(265));
  graphics_draw_line(ctx, GPoint(c.x, c.y + u), GPoint(c.x, c.y + u + 3));
  graphics_draw_line(ctx, GPoint(c.x - u / 2, c.y + u + 4), GPoint(c.x + u / 2, c.y + u + 4));
}

static void prv_icon_list(GContext *ctx, GPoint c, int u) {
  const int w = BIG ? 2 : 1, gap = u * 2 / 3 + 1;
  for (int i = -1; i <= 1; i++) {
    graphics_fill_rect(ctx, GRect(c.x - u, c.y + i * gap - w / 2, 2 * u + 1, w), 0, GCornerNone);
  }
}

static void prv_icon_arrow(GContext *ctx, GPoint c, int u, int direction) {
  graphics_draw_line(ctx, GPoint(c.x - u, c.y - direction * u / 2), GPoint(c.x, c.y + direction * u / 2));
  graphics_draw_line(ctx, GPoint(c.x + u, c.y - direction * u / 2), GPoint(c.x, c.y + direction * u / 2));
}

// What the button next to it does
static void prv_draw_hint(GContext *ctx, GPoint c, int r) {
  graphics_context_set_fill_color(ctx, colours()->accent);
  graphics_fill_circle(ctx, c, r);
  graphics_context_set_stroke_color(ctx, colours()->on_accent);
  graphics_context_set_fill_color(ctx, colours()->on_accent);
}

static void prv_icon_more(GContext *ctx, GPoint c, int u) {
  for (int i = -1; i <= 1; i++) {
    graphics_fill_circle(ctx, GPoint(c.x, c.y + i * u), BIG ? 2 : 1);
  }
}

static void prv_draw_frame(Layer *layer, GContext *ctx) {
  const GRect b = layer_get_bounds(layer);
  graphics_context_set_fill_color(ctx, colours()->accent);
  graphics_fill_rect(ctx, GRect(0, 0, b.size.w, HEAD_H), 0, GCornerNone);
  graphics_context_set_text_color(ctx, colours()->on_accent);
#if defined(PBL_ROUND)
  const int16_t inset = round_inset(14, HEAD_H) + 4;
  graphics_draw_text(ctx, s_chat.name, fonts_get_system_font(HEAD_FONT), GRect(inset, 8, b.size.w - 2 * inset, 24),
                     GTextOverflowModeTrailingEllipsis, GTextAlignmentCenter, NULL);
  const int r = 24, u = 4;
  const GPoint select = GPoint(prv_side(b.size.w - NUB + r), b.size.h / 2), mic = GPoint(prv_side(b.size.w - NUB / 2), select.y - 1);
  const GPoint down = GPoint(b.size.w / 2, b.size.h - 13);
#else
  graphics_draw_text(ctx, s_chat.name, fonts_get_system_font(HEAD_FONT), GRect(LEFT, BIG ? -1 : -2, b.size.w - 2 * LEFT, HEAD_H),
                     GTextOverflowModeTrailingEllipsis, GTextAlignmentLeft, NULL);
  const int r = SIDE, u = BIG ? 6 : 5;
  const GPoint select = GPoint(prv_side(b.size.w + SIDE / 4), HEAD_H + VIEW_H / 2), mic = GPoint(prv_side(b.size.w - SIDE * 2 / 5), select.y - 1);
  const GPoint down = GPoint(mic.x, b.size.h - SIDE - 6);
#endif
  if (!s_chat.count && !s_loaded) {
    return;
  }
  prv_draw_hint(ctx, select, r);
  graphics_context_set_stroke_width(ctx, PBL_IF_ROUND_ELSE(1, BIG ? 3 : 1));
  if (!s_chat.count) {
    prv_icon_mic(ctx, mic, u);
  } else {
    prv_icon_more(ctx, mic, u + PBL_IF_ROUND_ELSE(1, 0));
  }
  if (!s_chat.count) {
    return;
  }
  if (prv_more_below() || !prv_newest()) {
    graphics_context_set_stroke_color(ctx, colours()->mark);
    graphics_context_set_stroke_width(ctx, BIG ? 3 : 2);
    prv_icon_arrow(ctx, down, PBL_IF_ROUND_ELSE(6, u), 1);
  } else {
#if defined(PBL_ROUND)
    graphics_context_set_fill_color(ctx, colours()->accent);
    graphics_fill_circle(ctx, down, 10);
    graphics_context_set_fill_color(ctx, colours()->on_accent);
#else
    prv_draw_hint(ctx, GPoint(select.x, down.y), r);
#endif
    prv_icon_list(ctx, down, PBL_IF_ROUND_ELSE(5, u));
  }
}

// The line with who and when
static void prv_title(int i, char *line, size_t size) {
  const Message *m = &s_chat.messages[i];
  const bool own = m->flags & FLAG_OWN;
  char when[12];
  format_time(when, sizeof(when), m->at);
  if (!own && ((s_chat.flags & FLAG_DM) || !strcmp(m->sender, s_chat.name))) {
    snprintf(line, size, "%s", when);
  } else {
    // No room for a name and the time on the small screen
    snprintf(line, size, "%s  %s", own ? str(S_YOU) : m->sender, own || BIG ? when : "");
  }
}

#if defined(PBL_COLOR)
static GColor prv_line_colour(int i) {
  return s_chat.messages[i].flags & FLAG_OWN ? colours()->own_mark : colours()->mark;
}
#endif

// The frame of a message. On a round screen every one has it, as wide as the screen, and the selected one a thicker one.
static void prv_draw_mark(GContext *ctx, int i) {
  const int16_t top = s_tops[i] - PAD, h = s_heights[i] + 2 * PAD, head = prv_head_h() + PAD;
#if defined(PBL_ROUND)
  const GRect box = GRect(0, top, PBL_DISPLAY_WIDTH, h);
#else
  const GRect text = prv_text_box(0, 0), box = GRect(text.origin.x - 5, top, text.size.w + 8, h);
#endif
  const GRect name = GRect(box.origin.x, top, box.size.w, head);
#if defined(PBL_COLOR)
  GBitmap *tint = s_tint[!!(s_chat.messages[i].flags & FLAG_OWN)];
  if (tint && i == s_selected) {
    graphics_draw_bitmap_in_rect(ctx, tint, name);
  }
  graphics_context_set_fill_color(ctx, prv_line_colour(i));
  graphics_context_set_stroke_color(ctx, prv_line_colour(i));
#else
  graphics_context_set_fill_color(ctx, GColorBlack);
  graphics_fill_rect(ctx, name, 4, GCornersTop);
  graphics_context_set_stroke_color(ctx, GColorBlack);
#endif
#if defined(PBL_ROUND)
  const int16_t line = i == s_selected ? LINE + 1 : 1, seen = s_drawn;
  graphics_fill_rect(ctx, GRect(0, top, box.size.w, line), 0, GCornerNone);
  graphics_fill_rect(ctx, GRect(0, top + h - line, box.size.w, line), 0, GCornerNone);
  // Along the edge of the screen, and only where it can be seen
  for (int16_t y = top > seen ? top : seen; y < top + h && y < seen + VIEW_H; y++) {
    const int16_t on_screen = HEAD_H + y % VIEW_H, x = round_inset(on_screen, on_screen), w = line + 1;
    graphics_fill_rect(ctx, GRect(x, y, w, 1), 0, GCornerNone);
    graphics_fill_rect(ctx, GRect(PBL_DISPLAY_WIDTH - x - w, y, w, 1), 0, GCornerNone);
  }
#else
  for (int n = 0; n < LINE; n++) {
    graphics_draw_round_rect(ctx, grect_inset(box, GEdgeInsets(n)), 4 - n);
  }
#endif
}

static void prv_draw_picture(GContext *ctx, const Message *m, int16_t x, int16_t y) {
  GRect box = GRect(x, y, m->pic_w, m->pic_h);
  GBitmap *bitmap = picture_get(m->id);
  if (bitmap) {
    GRect size = gbitmap_get_bounds(bitmap);
    grect_align(&size, &box, GAlignCenter, true);
    graphics_draw_bitmap_in_rect(ctx, bitmap, size);
    return;
  }
  graphics_context_set_stroke_color(ctx, PBL_IF_COLOR_ELSE(colours()->line, GColorBlack));
  graphics_context_set_stroke_width(ctx, 1);
  graphics_draw_rect(ctx, box);
  box.origin.y += (box.size.h - look()->small_h) / 2 - 2;
  box.size.h = look()->small_h + 4;
  graphics_context_set_text_color(ctx, colours()->grey);
  graphics_draw_text(ctx, str(S_PHOTO), fonts_get_system_font(look()->small), box, GTextOverflowModeTrailingEllipsis, GTextAlignmentCenter, NULL);
}

// Three dots at the end of every screen of a long message but the last, and at the beginning of every one but the first
static void prv_draw_cuts(GContext *ctx, int i) {
  const GRect text = prv_text_box(0, 0);
  const int16_t x = text.origin.x + text.size.w / 2, apart = BIG ? 8 : 6, r = BIG ? 2 : 1;
  graphics_context_set_fill_color(ctx, PBL_IF_COLOR_ELSE(prv_line_colour(i), GColorBlack));
  for (int16_t end = (s_tops[i] / VIEW_H + 1) * VIEW_H; end < prv_bottom(i); end += VIEW_H) {
    for (int n = -1; n <= 1; n++) {
      graphics_fill_circle(ctx, GPoint(x + n * apart, end - CUT / 2 - 1), r);
      graphics_fill_circle(ctx, GPoint(x + n * apart, end + CUT / 2), r);
    }
  }
}

// An arrow back in front of the name: this is a reply. Returns what is left of the line.
static GRect prv_draw_reply(GContext *ctx, GRect line, GColor colour) {
  const int16_t head = BIG ? 5 : 4, w = BIG ? 14 : 11, up = BIG ? 6 : 5;
  const int16_t x = line.origin.x, y = line.origin.y + look()->small_h * 5 / 8 + up / 2;
  graphics_context_set_fill_color(ctx, colour);
  for (int i = 0; i < head; i++) {
    graphics_fill_rect(ctx, GRect(x + i, y - i, 1, 2 * i + LINE), 0, GCornerNone);
  }
  graphics_fill_rect(ctx, GRect(x + head, y, w - head, LINE), 0, GCornerNone);
  graphics_fill_rect(ctx, GRect(x + w - LINE, y - up, LINE, up), 0, GCornerNone);
  line.origin.x += w + 5;
  line.size.w -= w + 5;
  return line;
}

static void prv_draw_message(GContext *ctx, const Layer *layer, int i) {
  const Message *m = &s_chat.messages[i];
  const char *text = message_text(&s_chat, i);
  const bool own __attribute__((unused)) = m->flags & FLAG_OWN, selected = i == s_selected;
  const int16_t y = s_tops[i], head = prv_head_h();
  char line[SENDER_LEN + 16];
  prv_title(i, line, sizeof(line));
  GFont font = fonts_get_system_font(look()->small);
  GRect box = prv_text_box(y, look()->small_h);
#if defined(PBL_ROUND)
  const int16_t picture_x = (PBL_DISPLAY_WIDTH - m->pic_w) / 2;
  prv_draw_mark(ctx, i);
  const int16_t on_screen = HEAD_H + y % VIEW_H, edge = round_inset(on_screen + head / 4, on_screen + head) + 5, inset = edge > FLOW ? edge : FLOW;
  box = GRect(inset, y, PBL_DISPLAY_WIDTH - 2 * inset, look()->small_h);
#else
  const int16_t picture_x = box.origin.x;
  if (selected) {
    prv_draw_mark(ctx, i);
  } else if (i + 1 < s_chat.count && i + 1 != s_selected && s_group[i + 1] == s_group[i]) {
    graphics_context_set_fill_color(ctx, colours()->line);
    graphics_fill_rect(ctx, GRect(box.origin.x, prv_bottom(i) + GAP / 2, box.size.w, 1), 0, GCornerNone);
  }
#endif
  const GColor name = PBL_IF_COLOR_ELSE(selected ? colours()->text : own ? colours()->own_name : colours()->name,
                                        selected ? GColorWhite : GColorBlack);
  graphics_context_set_text_color(ctx, name);
  box.origin.y -= look()->small_h / 10;
  // The reactions to it go at the end of the line with the name, so that they never need a line of their own
  const char *reactions = message_reactions(&s_chat, i);
  if (reactions[0]) {
    int16_t w = graphics_text_layout_get_content_size(reactions, font, box, GTextOverflowModeTrailingEllipsis, GTextAlignmentRight).w + 2;
    w = w < box.size.w / 2 ? w : box.size.w / 2;  // the name keeps at least half
    graphics_draw_text(ctx, reactions, font, GRect(box.origin.x + box.size.w - w, box.origin.y, w, box.size.h), GTextOverflowModeTrailingEllipsis,
                       GTextAlignmentRight, NULL);
    box.size.w -= w + 4;
  }
  if (m->flags & FLAG_UNREAD) {
    box = look_draw_dot(ctx, box, look()->small_h, PBL_IF_COLOR_ELSE(GColorRed, selected ? GColorWhite : GColorBlack));
  }
  if (m->flags & FLAG_REPLY) {
    box = prv_draw_reply(ctx, box, name);
  }
  graphics_draw_text(ctx, line, font, box, GTextOverflowModeTrailingEllipsis, GTextAlignmentLeft, NULL);
  if (m->pic_h) {
    prv_draw_picture(ctx, m, picture_x, y + head + 3);
  }
  if (!text[0]) {
    return;
  }
  const int16_t before = head + prv_picture_h(i);
  graphics_context_set_text_color(ctx, colours()->text);
  // Laid out here line by line, also plain text: the system measures some texts a line shorter than it draws them
  rich_draw(ctx, layer, text, look()->text, look()->text_h, y + before, prv_lines_of(i), own, HEAD_H, HEAD_H + VIEW_H);
  prv_draw_cuts(ctx, i);
}

static void prv_draw_content(Layer *layer, GContext *ctx) {
  const int16_t top = -layer_get_frame(layer).origin.y;
  if (!s_chat.count) {
    const int16_t h = 3 * look()->title_h + 6, inset = PBL_IF_ROUND_ELSE(24, SIDE + 6);
    graphics_context_set_text_color(ctx, colours()->text);
    graphics_draw_text(ctx, s_note, fonts_get_system_font(look()->title),
                       GRect(inset, (VIEW_H - h) / 2 - 4, PBL_DISPLAY_WIDTH - 2 * inset, h), GTextOverflowModeWordWrap, GTextAlignmentCenter, NULL);
    return;
  }
  s_drawn = top;
  for (int i = 0; i < s_chat.count; i++) {
    if (prv_bottom(i) + PAD + LINE >= top && s_tops[i] - PAD - LINE <= top + VIEW_H) {
      prv_draw_message(ctx, layer, i);
    }
  }
}

// --- buttons ---

// A press meant for the previous chat must not answer the one that just appeared.
static bool prv_too_soon(void) {
  time_t s;
  uint16_t ms;
  time_ms(&s, &ms);
  // Seconds first: a chat picked from the list has no such time, and that many milliseconds don't fit into an int
  const time_t past = s - s_shown_s;
  return past >= 0 && past <= 1 && past * 1000 + ms - s_shown_ms < 500;
}

// The wearer has seen the messages, so the other Signal devices may know. A message that opened the app is not
// read as long as nobody does anything: the watch may be off the wrist.
static void prv_read(void) {
  if (!s_unread || !s_chat.count) {
    return;
  }
  s_unread = false;
  comm_read(s_chat.id, s_chat.messages[s_chat.count - 1].id);
  for (int i = 0; i < g_model.count; i++) {
    if (g_model.chats[i].id == s_chat.id) {
      g_model.chats[i].flags &= ~FLAG_UNREAD;
    }
  }
}

static void prv_used(void) {
  activity();
  if (!prv_too_soon()) {
    prv_read();
  }
}

static void prv_actions(void) {
  actions_window_push(s_chat.id, &s_chat.messages[s_selected]);
}

// The same for every message. Only an empty chat has nothing to choose from.
static void prv_answer(void) {
  if (s_chat.count) {
    prv_actions();
  } else if (s_loaded) {
    reply_dictate(s_chat.id, 0);
  }
}

static void prv_select(ClickRecognizerRef ref, void *context) {
  prv_used();
  if (!prv_too_soon()) {
    prv_answer();
  }
}

// Straight to speaking, without the menu
static void prv_hold(ClickRecognizerRef ref, void *context) {
  prv_used();
  if ((s_chat.count || s_loaded) && !prv_too_soon()) {
    vibes_short_pulse();
    reply_dictate(s_chat.id, 0);
  }
}

static void prv_up(ClickRecognizerRef ref, void *context) {
  prv_used();
  if (!s_chat.count || prv_too_soon()) {
    return;
  }
  if (prv_more_above()) {
    prv_scroll_to(s_target - VIEW_H, true);
  } else if (s_selected > 0) {
    prv_choose(s_selected - 1);
    prv_show_selected(true, true);
  }
}

static void prv_to_list(void) {
  comm_command(CMD_LIST, 0);
  window_stack_pop(true);
}

static void prv_go_down(bool repeating) {
  if (prv_more_below()) {
    prv_scroll_to(s_target + VIEW_H, true);
  } else if (!prv_newest()) {
    prv_choose(s_selected + 1);
    prv_show_selected(false, true);
  } else if (!repeating) {
    stay();  // in the app, also when a message opened it
    prv_to_list();
  }
}

static void prv_down(ClickRecognizerRef ref, void *context) {
  prv_used();
  if (s_chat.count && !prv_too_soon()) {
    prv_go_down(click_recognizer_is_repeating(ref));
  }
}

static void prv_go_back(void) {
  if (opened_by_message()) {
    leave();
  } else {
    prv_to_list();
  }
}

static void prv_back(ClickRecognizerRef ref, void *context) {
  prv_used();
  prv_go_back();
}

static void prv_clicks(void *context) {
  window_single_click_subscribe(BUTTON_ID_SELECT, prv_select);
  window_long_click_subscribe(BUTTON_ID_SELECT, 500, prv_hold, NULL);
  window_single_repeating_click_subscribe(BUTTON_ID_UP, 250, prv_up);
  window_single_repeating_click_subscribe(BUTTON_ID_DOWN, 250, prv_down);
  window_single_click_subscribe(BUTTON_ID_BACK, prv_back);
}

// --- touch ---

#if defined(PBL_TOUCH)
static int16_t s_pan_from;

// One tap only selects, as it may be meant to light the screen. The second one opens what the first was on,
// even if that has moved since.
static enum { TAP_NOTHING, TAP_MESSAGE, TAP_PHOTO, TAP_END } s_tapped;

static void prv_tapped(const Recognizer *recognizer, RecognizerEvent event) {
  if (event != RecognizerEvent_Completed) {
    return;
  }
  prv_used();
  if (prv_too_soon()) {
    return;
  }
  const int first = s_tapped;
  s_tapped = TAP_NOTHING;
  if (first != TAP_NOTHING && touch_is_double()) {
    const Message *m = &s_chat.messages[s_selected];
    if (first == TAP_END) {
      prv_go_down(false);
    } else if (first == TAP_PHOTO && m->pic_h) {
      photo_window_push(s_chat.id, m->id, m->pic_w, m->pic_h);
    } else {
      prv_answer();
    }
    return;
  }
  const GPoint p = tap_recognizer_get_tap_point(recognizer);
  const int16_t x = prv_side(p.x);
  if (x > PBL_DISPLAY_WIDTH - 40 && abs(p.y - (HEAD_H + VIEW_H / 2)) < 30) {
    s_tapped = TAP_MESSAGE;  // the selected one, like the button there
    return;
  }
  if (!s_chat.count) {
    return;
  }
  if (PBL_IF_ROUND_ELSE(p.y > PBL_DISPLAY_HEIGHT - FOOT - 8, x > PBL_DISPLAY_WIDTH - 40 && p.y > PBL_DISPLAY_HEIGHT - 60)) {
    if (prv_newest() && !prv_more_below()) {
      s_tapped = TAP_END;
    } else {
      prv_go_down(true);
    }
    return;
  }
  const int16_t y = p.y - HEAD_H + s_target;
  for (int i = 0; p.y >= HEAD_H && i < s_chat.count; i++) {
    if (y >= s_tops[i] - GAP / 2 && y < prv_bottom(i) + GAP / 2) {
      const Message *m = &s_chat.messages[i];
      s_tapped = m->pic_h && y >= s_tops[i] + prv_head_h() && y < s_tops[i] + prv_head_h() + prv_picture_h(i) ? TAP_PHOTO : TAP_MESSAGE;
      prv_choose(i);
      prv_show_selected(false, true);
      return;
    }
  }
}

// On by a screen: to more of the selected message, or to the one next to this screen in that direction
static void prv_turn(int by) {
  if (!by) {
    prv_scroll_to(s_pan_from, true);
    return;
  }
  if (by > 0 ? prv_more_below() : prv_more_above()) {
    prv_scroll_to(s_pan_from + by * VIEW_H, true);
    return;
  }
  const int16_t screen = s_pan_from + by * VIEW_H;
  int to = -1;
  for (int i = 0; screen >= 0 && screen <= s_max && i < s_chat.count; i++) {
    if (prv_first_screen(i) <= screen && prv_last_screen(i) >= screen && (to < 0 || by < 0)) {
      to = i;  // the first one there going down, the last one going up
    }
  }
  if (to < 0) {
    prv_scroll_to(s_pan_from, true);
    return;
  }
  prv_choose(to);
  prv_scroll_to(screen, true);
}

static void prv_panned(const Recognizer *recognizer, RecognizerEvent event) {
  const int16_t dy = pan_recognizer_get_delta_since_start(recognizer).y;
  switch (event) {
    case RecognizerEvent_Started:
      prv_used();
      s_pan_from = s_target;
      break;
    case RecognizerEvent_Updated:
    {
      // At most to the next screen, and not past the first or the last
      const int16_t by = dy > VIEW_H ? VIEW_H : dy < -VIEW_H ? -VIEW_H : dy, to = s_pan_from - by;
      prv_move(to < 0 ? 0 : to > s_max ? s_max : to, false);
      break;
    }
    case RecognizerEvent_Completed: {
      const int16_t speed = pan_recognizer_get_velocity(recognizer).y;
      prv_turn(dy + speed / 4 > VIEW_H / 4 ? -1 : dy + speed / 4 < -VIEW_H / 4 ? 1 : 0);
      break;
    }
    default:
      prv_scroll_to(s_pan_from, true);
      break;
  }
}

static void prv_swiped(const Recognizer *recognizer, RecognizerEvent event) {
  if (event == RecognizerEvent_Completed) {
    prv_used();
    prv_go_back();
  }
}

// Recognizers that were there during the touch that brought this screen up would miss the next one. So
// there are fresh ones each time, once that touch is over.
static Recognizer *s_touch[3];
static AppTimer *s_touch_timer;

static void prv_listen_to_touch(void *data) {
  s_touch_timer = NULL;
  for (int i = 0; i < 3; i++) {
    if (s_touch[i]) {
      window_detach_recognizer(s_window, s_touch[i]);
      recognizer_destroy(s_touch[i]);
    }
    s_touch[i] = i == 0   ? tap_recognizer_create(prv_tapped, NULL)
                 : i == 1 ? pan_recognizer_create(prv_panned, NULL, PanAxis_Vertical)
                          : swipe_recognizer_create(prv_swiped, NULL, SwipeDirection_Right);
    window_attach_recognizer(s_window, s_touch[i]);
  }
  s_tapped = TAP_NOTHING;
  touch_watch(true);
}
#endif

// --- window ---

static void prv_colour(void) {
  window_set_background_color(s_window, colours()->back);
#if defined(PBL_COLOR)
  for (int n = 0; n < 2; n++) {
    const GColor soft = n ? colours()->own_soft : colours()->soft;
    for (int i = 0; s_tint[n] && i < 64; i++) {
      gbitmap_get_data(s_tint[n])[i / 8 * gbitmap_get_bytes_per_row(s_tint[n]) + i % 8] = ((i / 8 + i) % 2 ? colours()->back : soft).argb;
    }
  }
#endif
}

static void prv_load(Window *window) {
  Layer *root = window_get_root_layer(window);
  const GRect b = layer_get_bounds(root);
  s_view = layer_create(GRect(0, HEAD_H, b.size.w, VIEW_H));
  s_content = layer_create(GRect(0, 0, b.size.w, VIEW_H));
  layer_set_update_proc(s_content, prv_draw_content);
#if defined(PBL_COLOR)
  s_tint[0] = gbitmap_create_blank(GSize(8, 8), GBitmapFormat8Bit);
  s_tint[1] = gbitmap_create_blank(GSize(8, 8), GBitmapFormat8Bit);
#endif
  layer_add_child(s_view, s_content);
  layer_add_child(root, s_view);
  s_frame = layer_create(b);
  layer_set_update_proc(s_frame, prv_draw_frame);
  layer_add_child(root, s_frame);
  prv_colour();
  window_set_click_config_provider(window, prv_clicks);
#if defined(PBL_TOUCH)
  window_set_touch_bridge_disabled(window, true);  // a tap means the message under the finger here
#endif
  prv_relayout();
  prv_show_selected(false, false);
}

static void prv_appear(Window *window) {
#if defined(PBL_TOUCH)
  if (!s_touch_timer) {
    s_touch_timer = app_timer_register(100, prv_listen_to_touch, NULL);
  }
#endif
  prv_pictures_soon();  // looking at a photo needed their memory
  on_chat_visible();
}

static void prv_disappear(Window *window) {
#if defined(PBL_TOUCH)
  if (s_touch_timer) {
    app_timer_cancel(s_touch_timer);
    s_touch_timer = NULL;
  }
  touch_watch(false);
#endif
}

static void prv_unload(Window *window) {
#if defined(PBL_TOUCH)
  memset(s_touch, 0, sizeof(s_touch));  // the window destroys them
#endif
  if (s_moving) {
    animation_unschedule(s_moving);
    s_moving = NULL;
  }
  if (s_picture_timer) {
    app_timer_cancel(s_picture_timer);
    s_picture_timer = NULL;
  }
  picture_clear();
  rich_forget();
  layer_destroy(s_frame);
  layer_destroy(s_content);
  layer_destroy(s_view);
#if defined(PBL_COLOR)
  for (int n = 0; n < 2; n++) {
    if (s_tint[n]) {
      gbitmap_destroy(s_tint[n]);
      s_tint[n] = NULL;
    }
  }
#endif
  window_destroy(window);
  s_window = NULL;
  s_chat.id = -1;
}

static void prv_push(void) {
  if (!s_window) {
    s_window = window_create();
    window_set_window_handlers(s_window, (WindowHandlers){.load = prv_load, .appear = prv_appear, .disappear = prv_disappear, .unload = prv_unload});
    window_stack_push(s_window, true);
  } else {
    prv_relayout();
    prv_show_selected(false, false);
  }
}

void chat_window_open(int32_t id, const char *name) {
  s_chat.id = id;
  s_chat.flags = 0;
  s_chat.count = 0;
  s_selected = 0;
  s_target = 0;
  s_loaded = false;
  s_unread = false;
  utf8_copy(s_chat.name, name, sizeof(s_chat.name));
  utf8_copy(s_note, str(S_LOADING), sizeof(s_note));
  prv_push();
}

void chat_window_show(const Conversation *c) {
  const bool same = s_window && s_chat.id == c->id;
  if (!same) {
    time_ms(&s_shown_s, &s_shown_ms);
  }
  // Somebody reading older messages stays there when something new comes in
  const bool reading = same && s_chat.count && (!prv_newest() || (c->count && c->messages[c->count - 1].id == s_chat.messages[s_selected].id));
  const int32_t selected = reading ? s_chat.messages[s_selected].id : -1;
  const int16_t offset = reading ? s_target - s_tops[s_selected] : 0;
  const bool opened = !same || !s_loaded, incoming = c->flags & FLAG_INCOMING;
  s_unread = (same && s_unread) || incoming || (c->flags & FLAG_UNREAD);
  s_chat = *c;
  rich_forget();
  s_loaded = true;
  s_selected = c->count ? c->count - 1 : 0;
  bool found = false;
  for (int i = 0; reading && i < c->count; i++) {
    if (c->messages[i].id == selected) {
      s_selected = i;
      found = true;
    }
  }
  utf8_copy(s_note, str(c->flags & FLAG_DM ? S_START : S_EMPTY), sizeof(s_note));
  if (!found) {
    s_target = 0;
  }
  prv_push();
  if (found && window_is_loaded(s_window)) {
    prv_scroll_to(s_tops[s_selected] + offset + VIEW_H / 2, false);  // the same screen of it
    prv_show_selected(false, false);
  }
  if (opened && !incoming && !opened_by_message()) {
    prv_read();  // somebody picked this chat to read it
  }
}

void chat_window_look(void) {
  if (s_window && window_is_loaded(s_window)) {
    prv_colour();
    prv_relayout();
    prv_show_selected(false, false);
  }
}

void chat_window_note(const char *text) {
  if (s_window && !s_chat.count && !s_loaded) {
    utf8_copy(s_note, text, sizeof(s_note));
    layer_mark_dirty(s_content);
  }
}

void chat_window_close(void) {
  if (s_window) {
    window_stack_remove(s_window, false);
  }
}

bool chat_window_on_top(void) {
  return s_window && window_stack_get_top_window() == s_window;
}

int32_t chat_window_chat(void) {
  return s_window ? s_chat.id : -1;
}
