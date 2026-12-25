#include "app.h"

// Text sizes and colours (settings on the phone) and everything that makes lists follow a round screen

#define KEY_SIZE 2
#define KEY_LEFT 3
#define KEY_DARK 4
#define KEY_COLOUR 5
#define KEY_LIKE_WATCH 6
#define KEY_TRYING 7  // set while the system's dark mode is asked for the first time
#define KEY_VIBE 8    // vibrate when a message comes in
#define EDGE 6  // between text and the edge of a round screen

// Bold wherever it fits: thin strokes are hard to read on these displays
// The regular 24 is too thin for reading, the bold 28 too heavy for anything but the large size
static const Look s_looks[SIZE_COUNT] = {
#if PBL_DISPLAY_WIDTH >= 200
  {FONT_KEY_GOTHIC_18_BOLD, FONT_KEY_GOTHIC_24_BOLD, FONT_KEY_GOTHIC_14_BOLD, 18, 28, 16, FONT_KEY_GOTHIC_18_BOLD, 21},
  {FONT_KEY_GOTHIC_24_BOLD, FONT_KEY_GOTHIC_24_BOLD, FONT_KEY_GOTHIC_18_BOLD, 24, 28, 21, FONT_KEY_GOTHIC_18_BOLD, 21},
  {FONT_KEY_GOTHIC_28_BOLD, FONT_KEY_GOTHIC_28_BOLD, FONT_KEY_GOTHIC_24_BOLD, 28, 33, 27, FONT_KEY_GOTHIC_28_BOLD, 32},
#else
  {FONT_KEY_GOTHIC_18, FONT_KEY_GOTHIC_18_BOLD, FONT_KEY_GOTHIC_14_BOLD, 18, 22, 16, FONT_KEY_GOTHIC_14, 17},
  {FONT_KEY_GOTHIC_18_BOLD, FONT_KEY_GOTHIC_24_BOLD, FONT_KEY_GOTHIC_14_BOLD, 18, 28, 16, FONT_KEY_GOTHIC_18, 21},
  {FONT_KEY_GOTHIC_24_BOLD, FONT_KEY_GOTHIC_28_BOLD, FONT_KEY_GOTHIC_18_BOLD, 24, 33, 21, FONT_KEY_GOTHIC_24, 27},
#endif
};
static uint8_t s_size = SIZE_MEDIUM;
static bool s_left, s_dark, s_like_watch;
static bool s_vibe = true;
static uint8_t s_colour;
static Colours s_colours;

const Look *look(void) {
  return &s_looks[s_size];
}

const Colours *colours(void) {
  return &s_colours;
}

#if defined(PBL_COLOR)
// The accent colours of the system (Settings > Themes), after our own violet. With each a lighter one that
// goes with dark, and a darker one that can be read on white.
// The system keeps the wearer's choice from apps: they get black. So that is a setting.
static const uint8_t s_accents[][3] = {
  {GColorVividVioletARGB8, GColorRichBrilliantLavenderARGB8, GColorImperialPurpleARGB8},
  {GColorSunsetOrangeARGB8, GColorMelonARGB8, GColorDarkCandyAppleRedARGB8},
  {GColorChromeYellowARGB8, GColorPastelYellowARGB8, GColorWindsorTanARGB8},
  {GColorYellowARGB8, GColorPastelYellowARGB8, GColorArmyGreenARGB8},
  {GColorGreenARGB8, GColorMintGreenARGB8, GColorDarkGreenARGB8},
  {GColorCyanARGB8, GColorCelesteARGB8, GColorMidnightGreenARGB8},
  {GColorVividCeruleanARGB8, GColorCelesteARGB8, GColorCobaltBlueARGB8},
  {GColorBabyBlueEyesARGB8, GColorBabyBlueEyesARGB8, GColorDukeBlueARGB8},
  {GColorLavenderIndigoARGB8, GColorRichBrilliantLavenderARGB8, GColorIndigoARGB8},
  {GColorShockingPinkARGB8, GColorRichBrilliantLavenderARGB8, GColorPurpleARGB8},
  {GColorBrilliantRoseARGB8, GColorMelonARGB8, GColorJazzberryJamARGB8},
};
#endif

GColor look_dark_accent(void) {
  return PBL_IF_COLOR_ELSE(((GColor){.argb = s_accents[s_colour][2]}), GColorBlack);
}

// --- the watch's dark mode ---

// PebbleOS tells apps since 4.45 (dark_mode_service_peek), but SDK 4.44 doesn't have it yet. Its functions are
// in the system's table of functions for apps, at a place that stays. The SDK's own trampolines lead to that
// table: light_is_on() is "push; movw r1, #offset; b.w jump", and jump begins with "adr r3, table address".
// Every step is checked; if one doesn't look as expected, the setting falls back to light. And should the
// first question ever end the app, it is not asked again.
// TODO: call dark_mode_service_peek() and _subscribe() directly once the SDK has them.
#define SLOT_PEEK 2736
#define SLOT_SUBSCRIBE 2740
#define SLOT_LIGHT_IS_ON 2544

typedef bool (*Peek)(void);
typedef void (*Subscribe)(void (*handler)(bool is_dark));

static const uint8_t *s_table;

// The number that "mov.w r1, #n" or "movw r1, #n" puts into r1, or -1
static int32_t prv_r1(uint16_t a, uint16_t b) {
  if (((b >> 8) & 0xf) != 1 || (b & 0x8000)) {
    return -1;
  }
  const uint32_t imm12 = ((a & 0x0400) >> 0) << 1 | ((b & 0x7000) >> 4) | (b & 0xff);  // i:imm3:imm8
  if ((a & 0xfbf0) == 0xf240) {
    return (int32_t)(((a & 0xf) << 12) | imm12);  // movw
  }
  if ((a & 0xfbef) != 0xf04f || (imm12 >> 10) == 0) {
    return -1;  // not mov.w, or one of the repeated patterns, which our numbers never are
  }
  const uint32_t value = 0x80 | (imm12 & 0x7f), rotate = imm12 >> 7;
  return (int32_t)((value >> rotate) | (value << (32 - rotate)));
}

static const uint8_t *prv_table(void) {
#if defined(__arm__)
  const WatchInfoVersion v = watch_info_get_firmware_version();
  if (v.major < 4 || (v.major == 4 && v.minor < 45)) {
    return NULL;
  }
  const uintptr_t shim = (uintptr_t)light_is_on & ~1u;
  const uint16_t *h = (const uint16_t *)shim;
  if (h[0] != 0xb40f || prv_r1(h[1], h[2]) != SLOT_LIGHT_IS_ON || (h[3] & 0xf800) != 0xf000 || (h[4] & 0xd000) != 0x9000) {
    return NULL;  // not "push {r0-r3}; mov r1, #2544; b.w"
  }
  // b.w: S, J1, J2, imm10, imm11
  const uint32_t s = (h[3] >> 10) & 1, j1 = (h[4] >> 13) & 1, j2 = (h[4] >> 11) & 1;
  uint32_t offset = (s << 24) | ((!(j1 ^ s)) << 23) | ((!(j2 ^ s)) << 22) | ((uint32_t)(h[3] & 0x3ff) << 12) | ((uint32_t)(h[4] & 0x7ff) << 1);
  if (s) {
    offset |= 0xfe000000u;
  }
  const uintptr_t jump = shim + 6 + 4 + offset;
  const uint16_t adr = *(const uint16_t *)jump;
  if ((adr & 0xff00) != 0xa300) {
    return NULL;  // not "adr r3, …"
  }
  const uintptr_t pointer = ((jump + 4) & ~3u) + (adr & 0xff) * 4;
  const uintptr_t table = *(const uint32_t *)pointer;
  if (table == 0xa8a8a8a8 || (table & 3)) {
    return NULL;
  }
  // The system's own light_is_on must be where our trampoline goes
  const uintptr_t known = *(const uint32_t *)(table + SLOT_LIGHT_IS_ON), peek = *(const uint32_t *)(table + SLOT_PEEK),
                  subscribe = *(const uint32_t *)(table + SLOT_SUBSCRIBE);
  const uintptr_t near = 0x400000;
  if (!(known & 1) || !(peek & 1) || !(subscribe & 1) || peek - known + near > 2 * near || subscribe - known + near > 2 * near) {
    return NULL;
  }
  return (const uint8_t *)table;
#else
  return NULL;
#endif
}

static bool __attribute__((unused)) prv_watch_dark(void) {
  return s_table && ((Peek)(*(const uint32_t *)(s_table + SLOT_PEEK)))();
}

static void prv_mix(void);

static void prv_watch_changed(bool is_dark) {
  if (s_like_watch) {
    prv_mix();
    on_look();
  }
}

static void prv_mix(void) {
#if defined(PBL_COLOR)
  const bool night = s_like_watch ? prv_watch_dark() : s_dark;
  if (s_colour >= ARRAY_LENGTH(s_accents)) {
    s_colour = 0;
  }
  const GColor accent = (GColor){.argb = s_accents[s_colour][0]}, light = (GColor){.argb = s_accents[s_colour][1]},
               dark = (GColor){.argb = s_accents[s_colour][2]};
  const bool warm = s_colour >= 5 && s_colour <= 8;  // orange goes with the blue ones, blue with all others
  s_colours = (Colours){
    .accent = accent, .on_accent = s_colour ? gcolor_legible_over(accent) : GColorWhite,
    .back = night ? GColorBlack : GColorWhite, .text = night ? GColorWhite : GColorBlack,
    .soft = night ? dark : light, .on_soft = night ? GColorWhite : dark,
    .mark = night || !s_colour ? accent : dark,
    .own_soft = warm ? (night ? GColorWindsorTan : GColorRajah) : night ? GColorCobaltBlue : GColorBabyBlueEyes,
    .own_mark = warm ? GColorOrange : night ? GColorPictonBlue : GColorBlueMoon,
    .own_name = warm ? (night ? GColorRajah : GColorWindsorTan) : night ? GColorPictonBlue : GColorCobaltBlue,
    .name = night ? light : dark, .grey = night ? GColorLightGray : GColorDarkGray, .line = night ? GColorDarkGray : GColorLightGray,
  };
#else
  s_colours = (Colours){.accent = GColorBlack, .on_accent = GColorWhite, .back = GColorWhite, .text = GColorBlack, .soft = GColorWhite,
                        .on_soft = GColorBlack, .mark = GColorBlack, .own_soft = GColorWhite, .own_mark = GColorBlack, .own_name = GColorBlack, .name = GColorBlack, .grey = GColorBlack, .line = GColorLightGray};
#endif
}

void look_load(void) {
  if (persist_exists(KEY_SIZE)) {
    s_size = persist_read_int(KEY_SIZE) % SIZE_COUNT;
  }
  s_left = persist_read_bool(KEY_LEFT);
  s_dark = persist_read_bool(KEY_DARK);
  s_colour = persist_read_int(KEY_COLOUR);
  s_vibe = persist_exists(KEY_VIBE) ? persist_read_bool(KEY_VIBE) : true;
  s_like_watch = persist_exists(KEY_LIKE_WATCH) ? persist_read_bool(KEY_LIKE_WATCH) : !persist_exists(KEY_DARK);
  s_table = persist_read_int(KEY_TRYING) == 1 ? NULL : prv_table();
  if (s_table) {
    const bool first = !persist_exists(KEY_TRYING);
    if (first) {
      persist_write_int(KEY_TRYING, 1);
    }
    prv_watch_dark();
    ((Subscribe)(*(const uint32_t *)(s_table + SLOT_SUBSCRIBE)))(prv_watch_changed);
    if (first) {
      persist_write_int(KEY_TRYING, 2);  // it worked
    }
  }
  prv_mix();
}

bool look_set(int flags) {
  const int size = flags & 3;
  const bool left = flags & LOOK_LEFT, dark = flags & LOOK_DARK, like_watch = flags & LOOK_LIKE_WATCH;
  const bool vibe = !(flags & LOOK_VIBE_OFF);
  const uint8_t colour = (flags / LOOK_COLOUR) % 16;
  if (size >= SIZE_COUNT || (size == s_size && left == s_left && dark == s_dark && colour == s_colour && like_watch == s_like_watch && vibe == s_vibe)) {
    return false;
  }
  s_size = size;
  s_left = left;
  s_dark = dark;
  s_colour = colour;
  s_like_watch = like_watch;
  s_vibe = vibe;
  persist_write_bool(KEY_VIBE, vibe);
  persist_write_bool(KEY_LIKE_WATCH, like_watch);
  persist_write_int(KEY_SIZE, size);
  persist_write_bool(KEY_LEFT, left);
  persist_write_bool(KEY_DARK, dark);
  persist_write_int(KEY_COLOUR, colour);
  prv_mix();
  return true;
}

// PebbleOS turns the picture around in left-handed mode, but doesn't tell apps: only since 4.48, with
// action_bar_layer_is_on_left(), which the SDK does not have yet. Until then it is a setting.
bool look_left(void) {
  return s_left;
}

bool look_vibe(void) {
  return s_vibe;
}

#if defined(PBL_ROUND)
static int32_t prv_sqrt(int32_t n) {
  int32_t x = n, y = (x + 1) / 2;
  while (y < x) {
    x = y;
    y = (x + n / x) / 2;
  }
  return x;
}
#endif

int16_t round_inset_in(int16_t margin, int16_t top, int16_t bottom) {
#if defined(PBL_ROUND)
  const int32_t middle = PBL_DISPLAY_WIDTH / 2, r = middle - margin;
  const int32_t a = abs(top - middle), b = abs(bottom - middle), far = a > b ? a : b;
  return far >= r ? middle : middle - prv_sqrt(r * r - far * far);
#else
  return margin;
#endif
}

int16_t round_inset(int16_t top, int16_t bottom) {
  return round_inset_in(0, top, bottom);
}

// Where a line of text fits into a cell
static GRect prv_line(const Layer *cell, int16_t y, int16_t h) {
  const int16_t w = layer_get_bounds(cell).size.w;
#if defined(PBL_ROUND)
  // Letters are lower in their line than its top, so measure there
  const GPoint at = layer_convert_point_to_screen(cell, GPoint(0, y));
  const int16_t inset = round_inset(at.y + h / 4, at.y + h) + EDGE;
#else
  const int16_t inset = 6;
#endif
  return GRect(inset, y, w > 2 * inset ? w - 2 * inset : 0, h);
}

int16_t look_row_height(bool sub, bool selected) {
  const Look *l = look();
  return l->title_h + (sub && PBL_IF_ROUND_ELSE(selected, true) ? l->sub_h : 0) + PBL_IF_ROUND_ELSE(selected ? 18 : 10, 6);
}

// The dot for something unread, in front of a line of text. Returns where the text goes then, and only that without ctx.
GRect look_draw_dot(GContext *ctx, GRect line, int16_t line_h, GColor dot) {
  const int r = BIG && line_h >= 24 ? 5 : 4, room = 2 * r + 5;
  if (ctx) {
    graphics_context_set_fill_color(ctx, dot);
    // Row by row: in a long layer the system's circles and round corners go wrong far down
    for (int y = -r; y <= r; y++) {
      int w = r;
      while (w * w + y * y > r * r + r) {
        w--;
      }
      graphics_fill_rect(ctx, GRect(line.origin.x + r - w, line.origin.y + line_h * 5 / 8 + y, 2 * w + 1, 1), 0, GCornerNone);
    }
  }
  line.origin.x += room;
  line.size.w -= room;
  return line;
}

void look_draw_row(GContext *ctx, const Layer *cell, const char *title, const char *sub, GColor dot) {
  const Look *l = look();
  const bool two = sub && sub[0] && PBL_IF_ROUND_ELSE(menu_cell_layer_is_highlighted(cell), true);
  const int16_t h = layer_get_bounds(cell).size.h;
  const int16_t y = (h - l->title_h - (two ? l->sub_h : 0)) / 2 - l->title_h / 8;
  GFont font = fonts_get_system_font(l->title);
  GRect line = prv_line(cell, y, l->title_h);
  if (!gcolor_equal(dot, GColorClear)) {
    line = look_draw_dot(ctx, line, l->title_h, dot);
  }
  graphics_draw_text(ctx, title, font, line, GTextOverflowModeTrailingEllipsis, GTextAlignmentLeft, NULL);
  if (two) {
    graphics_draw_text(ctx, sub, fonts_get_system_font(l->sub), prv_line(cell, y + l->title_h - 1, l->sub_h),
                       GTextOverflowModeTrailingEllipsis, GTextAlignmentLeft, NULL);
  }
}

int16_t look_header_height(void) {
  return BIG ? 24 : 18;
}

void look_draw_header(GContext *ctx, const Layer *cell, const char *text) {
  const int16_t h = layer_get_bounds(cell).size.h;
  graphics_context_set_fill_color(ctx, colours()->soft);
  graphics_fill_rect(ctx, layer_get_bounds(cell), 0, GCornerNone);
  graphics_context_set_text_color(ctx, colours()->on_soft);
  graphics_draw_text(ctx, text, fonts_get_system_font(BIG ? FONT_KEY_GOTHIC_18_BOLD : FONT_KEY_GOTHIC_14_BOLD), prv_line(cell, BIG ? -1 : -2, h),
                     GTextOverflowModeTrailingEllipsis, GTextAlignmentLeft, NULL);
}

void look_colour_menu(MenuLayer *menu, Window *window) {
  window_set_background_color(window, colours()->back);
  menu_layer_set_normal_colors(menu, colours()->back, colours()->text);
  menu_layer_set_highlight_colors(menu, colours()->accent, colours()->on_accent);
}

void look_setup_menu(MenuLayer *menu, Window *window) {
  look_colour_menu(menu, window);
  menu_layer_set_click_config_onto_window(menu, window);
  layer_add_child(window_get_root_layer(window), menu_layer_get_layer(menu));
}
