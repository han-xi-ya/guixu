"""Rebuild only Guixu's feature pictograms (requires Pillow); never touch brand art."""
from math import cos, sin, pi
from pathlib import Path

from PIL import Image, ImageDraw

OUT = Path(__file__).resolve().parents[1] / "internal/ui/logos"
WHITE = "#ffffff"
LIGHT = "#adfff1"


def paint(name, base):
    # A 96-unit canvas keeps the shapes editable; all strokes are at least
    # one logical pixel wide when the finished icon is displayed at 18px.
    image = Image.new("RGBA", (96, 96))
    d = ImageDraw.Draw(image)
    d.rounded_rectangle((2, 2, 93, 93), 23, fill=base)

    def line(points, color=WHITE, width=7):
        d.line(points, fill=color, width=width, joint="curve")

    if name == "quickwheel":
        for i in range(6):
            d.pieslice((15, 15, 81, 81), i * 60 - 86, i * 60 - 34,
                       fill="#ffc974" if i == 0 else WHITE)
        d.ellipse((34, 34, 62, 62), fill=base)
        d.ellipse((42, 42, 54, 54), fill="#ffc974")
    elif name == "nettest":
        d.arc((15, 24, 81, 89), 180, 360, fill=WHITE, width=8)
        line([(48, 56), (65, 34)], LIGHT)
        d.ellipse((41, 49, 55, 63), fill=WHITE)
        line([(28, 71), (68, 71)], width=6)
    elif name == "speedtest":
        # 满圈表盘 + 高转速指针 + 两缕速度线：区别于 nettest 的半环表。
        d.ellipse((17, 17, 79, 79), outline=WHITE, width=7)
        line([(48, 48), (67, 29)], LIGHT, 8)
        d.ellipse((40, 40, 56, 56), fill=WHITE)
        line([(21, 34), (29, 42)], width=5)
        line([(15, 48), (25, 48)], width=5)
    elif name == "lan":
        line([(48, 38), (48, 54)], LIGHT)
        line([(25, 64), (25, 53), (71, 53), (71, 64)], LIGHT)
        for x, y in [(48, 27), (25, 69), (71, 69)]:
            d.rounded_rectangle((x-12, y-9, x+12, y+9), 4, fill=WHITE)
    elif name == "publicip":
        d.ellipse((17, 17, 79, 79), outline=WHITE, width=7)
        d.ellipse((34, 17, 62, 79), outline=LIGHT, width=6)
        line([(20, 48), (76, 48)], width=6)
    elif name == "wifi":
        for r in [45, 31, 17]:
            d.arc((48-r, 71-r, 48+r, 71+r), 220, 320, fill=WHITE, width=7)
        d.ellipse((43, 65, 53, 75), fill=LIGHT)
    elif name == "portkill":
        line([(29, 18), (29, 35)])
        line([(48, 18), (48, 35)])
        d.rounded_rectangle((19, 33, 58, 57), 7, fill=WHITE)
        line([(38, 54), (38, 74), (49, 74)])
        line([(60, 52), (79, 71)], "#ffcf98")
        line([(79, 52), (60, 71)], "#ffcf98")
    elif name == "portscan":
        # A port list under a magnifier: three sockets, the lens inspecting
        # where a probe answered.
        for y in (24, 42, 60):
            d.rounded_rectangle((18, y-6, 46, y+6), 5, fill=WHITE)
        d.ellipse((42, 32, 76, 66), outline=LIGHT, width=7)
        line([(70, 60), (84, 74)], LIGHT, 8)
        line([(49, 49), (56, 56), (66, 44)], LIGHT, 5)
    elif name == "sysinfo":
        d.rounded_rectangle((14, 19, 82, 63), 6, outline=WHITE, width=7)
        line([(47, 60), (47, 74)])
        line([(30, 75), (66, 75)])
        line([(25, 44), (35, 44), (41, 33), (50, 51), (57, 41), (70, 41)], LIGHT, 5)
    elif name == "envcheck":
        line([(31, 25), (15, 42), (31, 57)])
        line([(63, 25), (79, 42), (63, 57)])
        line([(34, 65), (44, 75), (63, 54)], LIGHT, 8)
    elif name == "ai-cli":
        d.rounded_rectangle((14, 23, 82, 73), 8, outline=WHITE, width=6)
        line([(25, 36), (36, 46), (25, 56)], width=6)
        line([(43, 56), (58, 56)], width=6)
        d.polygon([(70, 13), (75, 26), (87, 31), (75, 36),
                   (70, 49), (65, 36), (53, 31), (65, 26)], fill=LIGHT)
    elif name == "terminal":
        d.rounded_rectangle((14, 20, 83, 75), 8, outline=WHITE, width=6)
        line([(26, 36), (37, 47), (26, 58)], LIGHT, 6)
        line([(45, 58), (68, 58)], width=6)
    elif name == "frpc":
        d.arc((15, 17, 81, 88), 180, 360, fill=WHITE, width=8)
        line([(18, 51), (18, 72)])
        line([(78, 51), (78, 72)])
        line([(30, 56), (63, 56)], LIGHT)
        line([(50, 43), (64, 56), (50, 69)], LIGHT)
    elif name == "taskbartb":
        # 屏幕上贴着一条半透明任务栏：窗口框 + 可透光的底栏 + 栏上小方块。
        d.rounded_rectangle((13, 15, 83, 71), 6, outline=WHITE, width=6)
        d.rounded_rectangle((13, 55, 83, 71), 5, fill="#ffffff54", outline=LIGHT, width=4)
        for x in (24, 38, 52):
            d.rectangle((x, 60, x + 7, 67), fill=LIGHT)
        d.ellipse((71, 60, 78, 67), fill=WHITE)
        line([(30, 34), (48, 46), (30, 46)], LIGHT, 5)
    elif name == "wsl":
        for x in [15, 34]:
            for y in [22, 41]:
                d.rectangle((x, y, x+14, y+14), fill="#8adfff")
        d.rounded_rectangle((34, 39, 82, 76), 6, fill="#172a40", outline=WHITE, width=5)
        line([(42, 48), (51, 57), (42, 66)], width=5)
        line([(55, 66), (70, 66)], LIGHT, 5)
    elif name == "system-hosts":
        d.rounded_rectangle((23, 14, 73, 82), 7, outline=WHITE, width=7)
        for y, x in [(33, 61), (48, 61), (63, 53)]:
            line([(35, y), (x, y)], LIGHT)
    elif name == "system-network":
        d.rounded_rectangle((16, 21, 80, 66), 7, outline=WHITE, width=7)
        for x in (31, 48, 65):
            line([(x, 32), (x, 44)], LIGHT)
        line([(28, 65), (28, 76), (68, 76), (68, 65)])
    elif name == "system-env":
        for y, x in [(25, 33), (48, 62), (71, 42)]:
            line([(17, y), (79, y)])
            d.ellipse((x-8, y-8, x+8, y+8), fill=LIGHT)
    elif name == "system-control":
        for x in (17, 53):
            for y in (17, 53):
                d.rounded_rectangle((x, y, x+26, y+26), 4, fill=WHITE if x == y else LIGHT)
    elif name == "system-regedit":
        for x, y in [(15, 53), (43, 53), (29, 29), (59, 16)]:
            d.rounded_rectangle((x, y, x+22, y+22), 3, fill=LIGHT if x == 59 else WHITE)
    elif name == "system-firewall":
        line([(48, 15), (76, 26), (73, 53), (64, 68), (48, 81),
              (32, 68), (23, 53), (20, 26), (48, 15)])
        line([(34, 46), (44, 56), (61, 37)], LIGHT)
    elif name == "system-compmgmt":
        d.rounded_rectangle((15, 18, 81, 63), 7, outline=WHITE, width=7)
        line([(48, 62), (48, 77), (29, 77), (67, 77)])
        line([(30, 42), (42, 42), (49, 31), (57, 49), (67, 49)], LIGHT)

    elif name == "json":
        # 一对花括号夹着两行键值：结构化数据的骨架。
        line([(38, 24), (29, 34), (29, 46), (20, 48), (29, 50), (29, 62), (38, 72)], width=6)
        line([(58, 24), (67, 34), (67, 46), (76, 48), (67, 50), (67, 62), (58, 72)], width=6)
        line([(39, 41), (57, 41)], LIGHT, 5)
        line([(39, 55), (57, 55)], LIGHT, 5)

    elif name == "qrcode":
        # 三个定位角 + 右下散布的数据模块：一眼是二维码。
        def finder(x, y):
            d.rectangle((x, y, x + 18, y + 18), outline=WHITE, width=6)
            d.rectangle((x + 7, y + 7, x + 11, y + 11), fill=LIGHT)
        finder(20, 20)
        finder(58, 20)
        finder(20, 58)
        for x, y in [(58, 58), (66, 58), (58, 66), (74, 58), (74, 66), (66, 74), (74, 74)]:
            d.rectangle((x, y, x + 6, y + 6), fill=WHITE)

    image.resize((64, 64), Image.Resampling.LANCZOS).save(OUT / (name + ".png"))


if __name__ == "__main__":
    import sys
    palette = {
        "quickwheel": "#97441c", "nettest": "#14735c",
        "speedtest": "#a97a12",
        "lan": "#2765aa", "publicip": "#226e85", "wifi": "#355ba0",
        "portkill": "#9c3e48", "portscan": "#7d3b62",
        "sysinfo": "#39566e", "envcheck": "#346b49",
        "ai-cli": "#51488e",
        "terminal": "#2a5468",
        "json": "#3f5fb0", "qrcode": "#2f7a5a",
        "frpc": "#67428a", "wsl": "#19557a",
        "taskbartb": "#47608f",
        "system-hosts": "#416791", "system-network": "#176e75",
        "system-env": "#4f628e", "system-control": "#315caa",
        "system-regedit": "#735494", "system-firewall": "#944852",
        "system-compmgmt": "#356c58",
    }
    only = set(sys.argv[1:])
    for feature, color in palette.items():
        if not only or feature in only:
            paint(feature, color)
