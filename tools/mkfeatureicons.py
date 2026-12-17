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
        "frpc": "#67428a", "wsl": "#19557a",
        "taskbartb": "#47608f",
    }
    only = set(sys.argv[1:])
    for feature, color in palette.items():
        if not only or feature in only:
            paint(feature, color)
