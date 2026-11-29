#!/usr/bin/env python3
"""Store art for HaptiPad: App Store and Google Play screenshots, the Play feature graphic and icon.

The controller comes from tools/preview (the same Skia scene the app draws). The text the app
draws with React Native on top of it (L1/L2/R1/R2, the status line) is added here, then each
screen gets a phone frame and a caption.

Run from app/:  python3 tools/store/make_screens.py [--readme]
Needs node with the app's npm dependencies and Pillow. Writes:
  store/apple/screenshot/<locale>/APP_IPHONE_67/NN.png   2868x1320, read by `eas metadata:push`
  store/google/<locale>/phoneScreenshots/NN.png          1920x1080
  store/google/<locale>/featureGraphic.png               1024x500
  store/google/icon.png                                  512x512
With --readme, only the pictures in the README instead:
  ../docs/screenshots/*.png
"""
import json
import os
import pathlib
import subprocess
import sys
import tempfile

from PIL import Image, ImageDraw, ImageFilter, ImageFont

APP = pathlib.Path(__file__).resolve().parents[2]
FONTS = APP / "node_modules/expo-dev-menu/android/src/debug/res/font"  # Inter (OFL)
BG_TOP, BG_BOTTOM = (18, 21, 40), (7, 8, 12)
ACCENT = {"blue": (61, 107, 255), "red": (255, 77, 106), "green": (46, 230, 168), "pink": (255, 102, 204)}

# scene in tools/preview, accent glow, status line (None: the app shows no line), caption
SCREENS = [
    ("playing", "blue", "connected:1:7",
     {"en-US": ("Your phone is a gamepad for your Mac", "Mac games and Windows games in CrossOver"),
      "ru": ("Телефон — геймпад для игр на Mac", "Игры для Mac и Windows-игры в CrossOver")}),
    ("rumble", "blue", "connected:1:6",
     {"en-US": ("Feel the game in your hands", "Rumble from the game and a click under every button"),
      "ru": ("Игра отдаётся в руках", "Вибрация из игры и отклик под каждой кнопкой")}),
    ("player2", "red", "connected:2:9",
     {"en-US": ("Gyro aim, analog triggers, touchpad", "The sticks appear right where your thumbs land"),
      "ru": ("Гироприцел, аналоговые курки, тачпад", "Стики появляются там, куда лёг палец")}),
    ("coop", "pink", "connected:4:8",
     {"en-US": ("Up to four players on one Mac", "Every phone is a controller of its own"),
      "ru": ("До четырёх игроков на одном Mac", "Каждый телефон — отдельный геймпад")}),
    ("pin", "green", "needsPin",
     {"en-US": ("Set up in a minute", "Menu bar app on the Mac, one PIN, the same Wi-Fi"),
      "ru": ("Подключение за минуту", "Значок в строке меню Mac, один PIN, та же Wi-Fi")}),
]
STATUS = {
    "en-US": {"connected": "MacBook · player {p} · {ms} ms", "needsPin": "PIN needed — tap ⋯ below"},
    "ru": {"connected": "MacBook · игрок {p} · {ms} мс", "needsPin": "Нужен PIN — нажми ⋯ ниже"},
}
FEATURE = {"en-US": ("HaptiPad", "Your phone is a gamepad\nfor games on your Mac"),
           "ru": ("HaptiPad", "Телефон — геймпад\nдля игр на Mac")}


def font(weight, size):
    return ImageFont.truetype(str(FONTS / f"inter_{weight}.ttf"), size)


FALLBACK = "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"  # Inter has no ⋯ (U+22EF)


def text_with_fallback(d, xy, text, f, fill):
    """Centre-bottom aligned text; characters Inter lacks are drawn with DejaVu."""
    alt = ImageFont.truetype(FALLBACK, round(f.size * 0.9))
    runs, cur = [], ""
    for ch in text:
        if ch == "⋯":
            if cur:
                runs.append((cur, f))
            runs.append((ch, alt))
            cur = ""
        else:
            cur += ch
    if cur:
        runs.append((cur, f))
    widths = [d.textlength(t, font=ff) for t, ff in runs]
    x = xy[0] - sum(widths) / 2
    for (t, ff), w in zip(runs, widths):
        d.text((x, xy[1]), t, font=ff, fill=fill, anchor="ls")
        x += w


def render_scenes(out, face="shapes"):
    """iPhone 6.9" landscape: 956x440 pt at 3x, safe area 62 pt on the sides and 21 pt below."""
    out.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, W="956", H="440", S="3", OUT_DIR=str(out), FACE=face,
               INSETS='{"top":0,"right":62,"bottom":21,"left":62}')
    subprocess.run(["node", str(APP / "tools/preview/build.mjs")], cwd=APP, env=env, check=True)
    return json.loads((out / "layout.json").read_text())


def add_app_text(img, L, status, locale):
    """What Controller.tsx draws in React Native: the shoulder labels and the status line."""
    s, u = L["S"], L["u"]
    d = ImageDraw.Draw(img)
    names = {"l1": "LB", "l2": "LT", "r1": "RB", "r2": "RT"} if L.get("face") == "letters" else {}
    for key, size in (("l1", 14), ("l2", 15), ("r1", 14), ("r2", 15)):
        r = L[key]
        f = font("bold", round(size * u * s))
        d.text(((r["x"] + r["w"] / 2) * s, (r["y"] + r["h"] / 2) * s), names.get(key, key.upper()), font=f,
               fill=(255, 255, 255, 140), anchor="mm")
    if not status:
        return img
    if status.startswith("connected"):
        _, p, ms = status.split(":")
        line = STATUS[locale]["connected"].format(p=p, ms=ms)
    else:
        line = STATUS[locale][status]
    tp = L["touchpad"]
    f = font("semibold", round(14 * u * s))
    x = (tp["x"] + tp["w"] / 2) * s
    y = (tp["y"] + tp["h"] - 10) * s - f.getmetrics()[1]
    text_with_fallback(d, (x, y), line, f, (232, 236, 245, 235))
    return img


def rounded_mask(size, radius):
    m = Image.new("L", size, 0)
    ImageDraw.Draw(m).rounded_rectangle([0, 0, size[0] - 1, size[1] - 1], radius, fill=255)
    return m


def phone(screen, width, island=True):
    """A landscape phone around the screen image: frame, edge highlight, and an iPhone's Dynamic
    Island (App Store) or the punch-hole camera of an Android phone (Google Play)."""
    k = width / screen.width
    sw, sh = width, round(screen.height * k)
    pt = sh / 440  # one point of the 440 pt short side
    bez = max(4, round(10 * pt))
    rad = round(55 * pt)
    w, h = sw + 2 * bez, sh + 2 * bez
    dev = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    d = ImageDraw.Draw(dev)
    d.rounded_rectangle([0, 0, w - 1, h - 1], rad + bez, fill=(24, 26, 34, 255))
    d.rounded_rectangle([0, 0, w - 1, h - 1], rad + bez, outline=(92, 98, 120, 255), width=max(2, bez // 4))
    dev.paste(screen.resize((sw, sh), Image.LANCZOS).convert("RGBA"), (bez, bez), rounded_mask((sw, sh), rad))
    if island:
        iw, ih = round(37 * pt), round(126 * pt)
        ix, iy = bez + round(11 * pt), bez + (sh - ih) // 2
        d.rounded_rectangle([ix, iy, ix + iw, iy + ih], iw // 2, fill=(0, 0, 0, 255))
    else:
        r = round(8 * pt)
        cx, cy = bez + round(24 * pt), bez + sh // 2
        d.ellipse([cx - r, cy - r, cx + r, cy + r], fill=(0, 0, 0, 255))
    return dev


def background(size, accent, center):
    w, h = size
    bg = Image.new("RGB", size)
    px = bg.load()
    for y in range(h):
        t = y / (h - 1)
        row = tuple(round(BG_TOP[i] + (BG_BOTTOM[i] - BG_TOP[i]) * t) for i in range(3))
        for x in range(w):
            px[x, y] = row
    glow = Image.new("L", size, 0)
    gx, gy = center
    rx, ry = w * 0.34, h * 0.30
    ImageDraw.Draw(glow).ellipse([gx - rx, gy - ry, gx + rx, gy + ry], fill=120)
    glow = glow.filter(ImageFilter.GaussianBlur(min(w, h) * 0.12))
    bg.paste(Image.new("RGB", size, ACCENT[accent]), (0, 0), glow)
    return bg


def screenshot(screen, size, accent, title, subtitle, island=True):
    w, h = size
    k = h / 1320
    dev = phone(screen, round(0.85 * w) if w / h < 2 else round(1950 * k), island)
    top = h - dev.height - round(56 * k)
    canvas = background(size, accent, (w // 2, top + dev.height // 2))
    shadow = Image.new("L", size, 0)
    x = (w - dev.width) // 2
    shadow.paste(dev.getchannel("A"), (x, top + round(24 * k)))
    canvas.paste((0, 0, 0), (0, 0), shadow.filter(ImageFilter.GaussianBlur(40 * k)).point(lambda v: v * 0.6))
    canvas.paste(dev, (x, top), dev)
    d = ImageDraw.Draw(canvas)
    title_font = font("bold", round(96 * k if w / h > 2 else 70 * k * 1320 / 1080))
    sub_font = font("medium", round(50 * k if w / h > 2 else 38 * k * 1320 / 1080))
    title_y = top * 0.30
    d.text((w / 2, title_y), title, font=title_font, fill=(246, 248, 252), anchor="mt")
    d.text((w / 2, title_y + title_font.size * 1.28), subtitle, font=sub_font, fill=(178, 186, 206), anchor="mt")
    return canvas


def framed(screen, size, accent):
    """The phone alone on the background, for the README."""
    w, h = size
    dev = phone(screen, round(0.86 * w))
    x, y = (w - dev.width) // 2, (h - dev.height) // 2
    canvas = background(size, accent, (w // 2, h // 2))
    shadow = Image.new("L", size, 0)
    shadow.paste(dev.getchannel("A"), (x, y + round(h * 0.02)))
    canvas.paste((0, 0, 0), (0, 0), shadow.filter(ImageFilter.GaussianBlur(h * 0.03)).point(lambda v: v * 0.6))
    canvas.paste(dev, (x, y), dev)
    return canvas


# README pictures: name, scene, button face, accent, status line
README = [
    ("hero", "player2", "shapes", "red", "connected:2:9"),
    ("shapes", "playing", "shapes", "blue", "connected:1:7"),
    ("letters", "playing", "letters", "green", "connected:1:7"),
    ("sticks", "press", "shapes", "blue", "connected:1:7"),
    ("coop", "coop", "shapes", "pink", "connected:4:8"),
    ("pairing", "pin", "shapes", "green", "needsPin"),
]


def readme():
    out = APP.parent / "docs/screenshots"
    out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        raw = pathlib.Path(tmp)
        layouts = {face: render_scenes(raw / face, face) for face in ("shapes", "letters")}
        for name, scene, face, accent, status in README:
            screen = add_app_text(Image.open(raw / face / f"{scene}.png").convert("RGBA"), layouts[face], status, "en-US")
            if name == "hero":
                img = screenshot(screen, (1600, 736), accent, "Your phone is a gamepad for your Mac",
                                 "Mac games and Windows games in CrossOver")
            else:
                img = framed(screen, (1200, 600), accent)
            img.save(out / f"{name}.png", optimize=True)
    print("wrote", out)


def feature_graphic(screen, icon, locale):
    size = (1024, 500)
    name, tagline = FEATURE[locale]
    dev = phone(screen, 470, island=False)
    canvas = background(size, "blue", (780, 250))
    dx, dy = 1024 - dev.width - 36, (500 - dev.height) // 2
    shadow = Image.new("L", size, 0)
    shadow.paste(dev.getchannel("A"), (dx, dy + 10))
    canvas.paste((0, 0, 0), (0, 0), shadow.filter(ImageFilter.GaussianBlur(16)).point(lambda v: v * 0.6))
    canvas.paste(dev, (dx, dy), dev)
    ic = icon.resize((128, 128), Image.LANCZOS)
    canvas.paste(ic, (56, 74), rounded_mask((128, 128), 29))
    d = ImageDraw.Draw(canvas)
    d.text((56, 236), name, font=font("bold", 64), fill=(246, 248, 252), anchor="ls")
    d.multiline_text((56, 290), tagline, font=font("medium", 30), fill=(178, 186, 206), spacing=10)
    return canvas


def main():
    if "--readme" in sys.argv[1:]:
        readme()
        return
    with tempfile.TemporaryDirectory() as tmp:
        raw = pathlib.Path(tmp)
        L = render_scenes(raw)
        icon = Image.open(APP / "assets/icon.png").convert("RGB")
        out_google = APP / "store/google"
        out_google.mkdir(parents=True, exist_ok=True)
        icon.resize((512, 512), Image.LANCZOS).save(out_google / "icon.png")
        for locale in ("en-US", "ru"):
            apple = APP / f"store/apple/screenshot/{locale}/APP_IPHONE_67"
            play = out_google / locale / "phoneScreenshots"
            for p in (apple, play):
                p.mkdir(parents=True, exist_ok=True)
                for old in p.glob("*.png"):
                    old.unlink()
            for i, (scene, accent, status, captions) in enumerate(SCREENS, 1):
                screen = add_app_text(Image.open(raw / f"{scene}.png").convert("RGBA"), L, status, locale)
                title, sub = captions[locale]
                screenshot(screen, (2868, 1320), accent, title, sub).save(apple / f"{i:02d}.png", optimize=True)
                screenshot(screen, (1920, 1080), accent, title, sub, island=False).save(play / f"{i:02d}.png", optimize=True)
                if scene == "playing":
                    feature_graphic(screen, icon, locale).save(out_google / locale / "featureGraphic.png")
            print("wrote", apple, play)


if __name__ == "__main__":
    main()
