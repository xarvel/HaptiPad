#!/usr/bin/env python3
"""Builds the HaptiPad installer disk image (drag the app to Applications) on Linux, without hdiutil.

    mac/package/make-dmg.py --app mac/dist/HaptiPad.app --out mac/dist/HaptiPad-<version>.dmg

The app must already be signed, notarized and stapled (package/sign.sh or sign-yubikey.sh); sign,
notarize and staple the .dmg afterwards (README, "Building and signing the Mac app").

Tools (paths through the environment):
  MKFS_HFSPLUS  mkfs.hfsplus from hfsprogs                      (default: mkfs.hfsplus)
  HFS_TOOL      hfsplus from github.com/mozilla/libdmg-hfsplus   (default: hfsplus)
  DMG_TOOL      dmg from the same project                        (default: dmg)
Python: Pillow, ds_store and mac_alias (pip), found on sys.path or in $DMG_PYLIB.

What it makes: an HFS+ volume with HaptiPad.app, a link to /Applications, a background picture with
an arrow, the app icon as the volume icon, and a .DS_Store that opens the window at the right size
with the two icons in place. The .DS_Store points at the background through an alias and a
bookmark built from the image itself (volume name, creation date, UUID, catalog node IDs), as
Finder would have written them on a Mac. The volume is compressed into a UDIF image (zlib).
"""
import argparse
import datetime
import hashlib
import os
import shutil
import struct
import subprocess
import sys
import tempfile
import uuid

if os.environ.get("DMG_PYLIB"):
    sys.path.insert(0, os.environ["DMG_PYLIB"])

from PIL import Image, ImageDraw, ImageFilter, ImageFont  # noqa: E402
from ds_store import DSStore  # noqa: E402
from mac_alias import (  # noqa: E402
    ALIAS_FIXED_DISK, ALIAS_KIND_FILE, Alias, Bookmark, Data, TargetInfo, URL, VolumeInfo,
    kBookmarkCNIDPath, kBookmarkContainingFolder, kBookmarkCreationOptions, kBookmarkFileCreationDate,
    kBookmarkFileProperties, kBookmarkPath, kBookmarkUID, kBookmarkUserName, kBookmarkVolumeCreationDate,
    kBookmarkVolumeIsRoot, kBookmarkVolumeName, kBookmarkVolumePath, kBookmarkVolumeProperties,
    kBookmarkVolumeSize, kBookmarkVolumeURL, kBookmarkVolumeUUID, kBookmarkWasFileReference,
    kCFURLResourceIsRegularFile, kCFURLVolumeSupportsPersistentIDs,
)

W, H = 600, 400                    # the window, in points; the background has the same size
ICON = 128                         # icon size in the window
APP_AT, APPS_AT = (150, 180), (450, 180)   # icon centres
MAC_EPOCH = datetime.datetime(1904, 1, 1, tzinfo=datetime.timezone.utc)
HFS_UUID_NAMESPACE = uuid.UUID("b3e20f39-f292-11d6-97a4-00306543ecac")  # xnu hfs_getvoluuid


def run(*cmd, quiet=False):
    r = subprocess.run([str(c) for c in cmd], capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit(f"{' '.join(map(str, cmd))} failed ({r.returncode}):\n{r.stdout[-2000:]}{r.stderr[-2000:]}")
    return r.stdout


def font(paths, size):
    for p in paths:
        if p and os.path.exists(p):
            return ImageFont.truetype(p, size)
    return ImageFont.load_default(size)


def background(path, bold_font, text_font):
    """A slate background (labels read well in light and dark mode alike) with an arrow."""
    img = Image.new("RGB", (W, H))
    px = img.load()
    top, bottom = (0x76, 0x7F, 0x9B), (0x5E, 0x66, 0x82)
    for y in range(H):
        t = y / (H - 1)
        row = tuple(round(top[i] + (bottom[i] - top[i]) * t) for i in range(3))
        for x in range(W):
            px[x, y] = row
    glow = Image.new("L", (W, H), 0)
    ImageDraw.Draw(glow).ellipse([W * 0.18, H * 0.12, W * 0.82, H * 0.78], fill=70)
    img.paste((0x8C, 0x9C, 0xD8), (0, 0), glow.filter(ImageFilter.GaussianBlur(60)))
    arrow = Image.new("L", (W, H), 0)
    a = ImageDraw.Draw(arrow)
    y = APP_AT[1]
    x0, x1 = APP_AT[0] + ICON // 2 + 28, APPS_AT[0] - ICON // 2 - 28
    a.rounded_rectangle([x0, y - 5, x1 - 24, y + 5], 5, fill=235)
    a.polygon([(x1 - 32, y - 21), (x1, y), (x1 - 32, y + 21)], fill=235)
    img.paste((255, 255, 255), (0, 0), arrow)
    d = ImageDraw.Draw(img, "RGBA")
    d.text((W / 2, 58), "HaptiPad", font=bold_font, fill=(255, 255, 255, 245), anchor="mm")
    d.text((W / 2, 336), "Drag HaptiPad to Applications, then open it", font=text_font,
           fill=(255, 255, 255, 225), anchor="mm")
    img.save(path, dpi=(72, 72))


def header(img):
    """The HFS+ volume header fields the alias and the bookmark need."""
    with open(img, "rb") as f:
        f.seek(1024)
        h = f.read(512)
    if h[0:2] != b"H+":
        sys.exit("not an HFS+ volume")
    create = struct.unpack(">I", h[16:20])[0]
    block_size, total_blocks = struct.unpack(">II", h[40:48])
    next_cnid = struct.unpack(">I", h[64:68])[0]
    volume_id = h[80 + 24:80 + 32]          # finderInfo[6..7]
    return {"create": create, "size": block_size * total_blocks, "next_cnid": next_cnid,
            "uuid": str(uuid.uuid3(HFS_UUID_NAMESPACE, volume_id)).upper()}


def next_cnid(img):
    return header(img)["next_cnid"]


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("--app", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--volname", default="HaptiPad")
    ap.add_argument("--font-dir", default=os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "app",
                    "node_modules", "expo-dev-menu", "android", "src", "debug", "res", "font"),
                    help="a folder with inter_bold.ttf and inter_medium.ttf (Inter, OFL); DejaVu otherwise")
    a = ap.parse_args()
    mkfs = os.environ.get("MKFS_HFSPLUS", "mkfs.hfsplus")
    hfs = os.environ.get("HFS_TOOL", "hfsplus")
    dmg = os.environ.get("DMG_TOOL", "dmg")
    app = os.path.abspath(a.app.rstrip("/"))
    app_name = os.path.basename(app)
    vol = a.volname
    icns = os.path.join(app, "Contents", "Resources", "AppIcon.icns")
    for p in (app, icns):
        if not os.path.exists(p):
            sys.exit(f"missing: {p}")

    # The staging copy needs plain modes; a folder with default ACLs (or a tool that keeps their
    # masks open) would turn 644 into 664 or 674. DMG_WORKDIR picks another place than /tmp.
    work = tempfile.mkdtemp(prefix="make-dmg-", dir=os.environ.get("DMG_WORKDIR", "/tmp"))
    try:
        bg = os.path.join(work, "background.png")
        background(bg, font([os.path.join(a.font_dir, "inter_bold.ttf"), "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"], 34),
                   font([os.path.join(a.font_dir, "inter_medium.ttf"), "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"], 15))

        stage = os.path.join(work, "stage")
        os.mkdir(stage)
        shutil.copytree(app, os.path.join(stage, app_name), symlinks=True)
        # Plain modes in the image whatever the build machine's umask and ACLs did: folders and
        # executables 755, everything else 644.
        for top, dirs, files in os.walk(os.path.join(stage, app_name)):
            os.chmod(top, 0o755)
            for f in files:
                p = os.path.join(top, f)
                if not os.path.islink(p):
                    want = 0o755 if os.path.basename(top) == "MacOS" else 0o644
                    os.chmod(p, want)
                    if os.stat(p).st_mode & 0o7777 != want:
                        sys.exit(f"{p}: mode {oct(os.stat(p).st_mode)} after chmod {oct(want)} (ACLs?); set DMG_WORKDIR")

        used = sum(int(run("du", "-sk", p).split()[0]) for p in (stage, bg, icns))
        size_mb = max(8, int(used * 1.25 / 1024) + 4)
        img = os.path.join(work, "volume.hfs")
        with open(img, "wb") as f:
            f.truncate(size_mb * 1024 * 1024)
        run(mkfs, "-v", vol, img)

        # The background first, so that its catalog node IDs are known for the alias.
        dir_cnid = next_cnid(img)
        run(hfs, img, "mkdir", "/.background")
        file_cnid = next_cnid(img)
        run(hfs, img, "add", bg, "/.background/background.png")
        if next_cnid(img) != file_cnid + 1 or file_cnid != dir_cnid + 1:
            sys.exit("unexpected catalog node IDs")
        run(hfs, img, "add", icns, "/.VolumeIcon.icns")
        run(hfs, img, "attr", "/", "C")                     # the volume shows its custom icon
        run(hfs, img, "addall", stage, "/")
        run(hfs, img, "symlink", "/Applications", "/Applications")

        h = header(img)
        created = MAC_EPOCH + datetime.timedelta(seconds=h["create"])
        alias = Alias()
        alias.volume = VolumeInfo(vol.encode(), created, b"H+", ALIAS_FIXED_DISK, 0, b"\0\0")
        alias.volume.posix_path = f"/Volumes/{vol}".encode()
        alias.target = TargetInfo(ALIAS_KIND_FILE, b"background.png", dir_cnid, file_cnid, created, b"\0\0\0\0", b"\0\0\0\0")
        alias.target.folder_name = b".background"
        alias.target.posix_path = b"/.background/background.png"
        alias.target.carbon_path = vol.encode() + b":.background:\0background.png"
        alias.target.cnid_path = [dir_cnid]
        bookmark = Bookmark([(1, {
            kBookmarkPath: [".background", "background.png"],
            kBookmarkCNIDPath: [dir_cnid, file_cnid],
            kBookmarkFileCreationDate: created,
            kBookmarkFileProperties: Data(struct.pack(b"<QQQ", kCFURLResourceIsRegularFile, 0x0F, 0)),
            kBookmarkContainingFolder: 0,
            kBookmarkVolumePath: f"/Volumes/{vol}",
            kBookmarkVolumeIsRoot: False,
            kBookmarkVolumeURL: URL(f"file:///Volumes/{vol}"),
            kBookmarkVolumeName: vol,
            kBookmarkVolumeSize: h["size"],
            kBookmarkVolumeCreationDate: created,
            kBookmarkVolumeUUID: h["uuid"],
            kBookmarkVolumeProperties: Data(struct.pack(b"<QQQ", 0x81 | kCFURLVolumeSupportsPersistentIDs,
                                                        0x13EF | kCFURLVolumeSupportsPersistentIDs, 0)),
            kBookmarkCreationOptions: 512,
            kBookmarkWasFileReference: True,
            kBookmarkUserName: "unknown",
            kBookmarkUID: 99,
        })])

        dsfile = os.path.join(work, "DS_Store")
        with DSStore.open(dsfile, "w+") as ds:
            ds["."]["bwsp"] = {
                "ShowStatusBar": False, "WindowBounds": f"{{{{200, 120}}, {{{W}, {H}}}}}",
                "ContainerShowSidebar": False, "PreviewPaneVisibility": False, "SidebarWidth": 0,
                "ShowTabView": False, "ShowToolbar": False, "ShowPathbar": False, "ShowSidebar": False,
            }
            ds["."]["icvp"] = {
                "viewOptionsVersion": 1, "backgroundType": 2, "backgroundImageAlias": alias.to_bytes(),
                "backgroundColorRed": 1.0, "backgroundColorGreen": 1.0, "backgroundColorBlue": 1.0,
                "gridOffsetX": 0.0, "gridOffsetY": 0.0, "gridSpacing": 100.0, "arrangeBy": "none",
                "showIconPreview": False, "showItemInfo": False, "labelOnBottom": True,
                "textSize": 13.0, "iconSize": float(ICON), "scrollPositionX": 0.0, "scrollPositionY": 0.0,
            }
            ds["."]["pBBk"] = bookmark
            ds["."]["vSrn"] = ("long", 1)
            ds[app_name]["Iloc"] = APP_AT
            ds["Applications"]["Iloc"] = APPS_AT
        run(hfs, img, "add", dsfile, "/.DS_Store")

        listing = run(hfs, img, "ls", "/")
        for name in (app_name, "Applications", ".background", ".DS_Store", ".VolumeIcon.icns"):
            if name not in listing:
                sys.exit(f"{name} is missing from the volume:\n{listing}")

        out = os.path.abspath(a.out)
        tmp_out = out + ".tmp"
        run(dmg, "-c", "zlib", "-l", "9", "build", img, tmp_out)
        # the image must give back the volume byte for byte
        back = os.path.join(work, "back.hfs")
        run(dmg, "extract", tmp_out, back)
        if hashlib.sha256(open(back, "rb").read()).digest() != hashlib.sha256(open(img, "rb").read()).digest():
            sys.exit("the compressed image does not give back the volume")
        os.replace(tmp_out, out)
        print(f"{out}: volume {vol}, {size_mb} MB HFS+, CNIDs .background {dir_cnid} background.png {file_cnid}, "
              f"UUID {h['uuid']}, {os.path.getsize(out)} bytes")
    finally:
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    main()
