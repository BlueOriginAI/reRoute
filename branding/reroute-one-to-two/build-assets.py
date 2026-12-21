#!/usr/bin/env python3
"""Render the chosen reRoute mark and font-independent brand deliverables."""
from pathlib import Path
import json, subprocess, functools
import xml.etree.ElementTree as ET
from fontTools.ttLib import TTFont
from fontTools.pens.svgPathPen import SVGPathPen
from fontTools.pens.transformPen import TransformPen

ROOT=Path(__file__).resolve().parent
ORANGE='#EF6A44'; INK='#171717'
PATH='M162 420 H247 C342 420 370 350 453 283 C485 257 516 244 560 244 H814 C858 244 894 280 894 324 C894 368 858 404 814 404 H583 C527 404 494 446 443 476 C421 489 400 499 383 500 C400 501 421 511 443 524 C494 554 527 596 583 596 H814 C858 596 894 632 894 676 C894 720 858 756 814 756 H560 C516 756 485 743 453 717 C370 650 342 580 247 580 H162 C118 580 82 544 82 500 C82 456 118 420 162 420 Z'
TRANSFORM='matrix(1 0 0 1.1328125 24 -54.40625)'

# The editable vector is the geometry source after the first export.
master=ROOT/'mark.svg'
if master.exists():
    element=ET.parse(master).getroot()
    paths=element.findall('.//{http://www.w3.org/2000/svg}path')
    if element.get('viewBox')!='0 0 1024 1024' or len(paths)!=1:
        raise ValueError('mark.svg requires a 1024-unit viewBox and one closed path')
    PATH=paths[0].get('d')
    TRANSFORM=paths[0].get('transform','matrix(1 0 0 1 0 0)')

def mark(fill='#000000'):
    return f'<path fill="{fill}" transform="{TRANSFORM}" d="{PATH}"/>'

def svg(w,h,body,title='reRoute — one input, two outputs'):
    return f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}" role="img"><title>{title}</title>{body}</svg>\n'

def icon():
    return f'<rect width="1024" height="1024" rx="224" fill="{ORANGE}"/><g transform="translate(76.8 76.8) scale(0.85)">'+mark('#FFFFFF')+'</g>'

def nested(x,y,n,body):
    return f'<g transform="translate({x} {y}) scale({n/1024})">{body}</g>'

@functools.lru_cache()
def font(bold):
    return TTFont('/System/Library/Fonts/Supplemental/Arial'+(' Bold' if bold else '')+'.ttf')

def outlined(text,x,y,size,fill=INK,bold=False):
    f=font(bold);glyphs=f.getGlyphSet();cmap=f.getBestCmap();pen=SVGPathPen(glyphs);cursor=0;previous=None
    kern={}
    if 'kern' in f:
        for table in f['kern'].kernTables:
            if hasattr(table,'kernTable'):kern.update(table.kernTable)
    for ch in text:
        name=cmap[ord(ch)]
        if previous:cursor+=kern.get((previous,name),0)
        glyphs[name].draw(TransformPen(pen,(1,0,0,1,cursor,0)))
        cursor+=glyphs[name].width;previous=name
    scale=size/f['head'].unitsPerEm
    return f'<path fill="{fill}" transform="translate({x} {y}) scale({scale} {-scale})" d="{pen.getCommands()}"/>',cursor*scale

def label(text,x,y,size=18,fill='#777777',bold=False):
    return outlined(text,x,y,size,fill,bold)[0]

def save(name,body):
    (ROOT/name).write_text(body)

def render(source,target,size):
    subprocess.run(['magick','-background','none','-density','96',str(ROOT/source),'-resize',f'{size}x{size}','-depth','8','PNG32:'+str(ROOT/target)],check=True)

save('mark.svg',svg(1024,1024,mark()))
save('mark-orange.svg',svg(1024,1024,mark(ORANGE)))
save('mark-white.svg',svg(1024,1024,mark('#FFFFFF')))
save('app-icon.svg',svg(1024,1024,icon()))
for n in (16,24,32,48,64,128,256,512,1024):render('app-icon.svg',f'app-icon-{n}.png',n)
render('mark.svg','menu-bar.png',22)
render('mark.svg','menu-bar@2x.png',44)
render('mark-white.svg','menu-bar-white@2x.png',44)

word,width=outlined('reRoute',402,284,224,INK,True)
lockup_width=round(432+width)
for name,color,textcolor in [('logo-horizontal.svg',ORANGE,INK),('logo-horizontal-mono.svg','#000000','#000000'),('logo-horizontal-white.svg','#FFFFFF','#FFFFFF')]:
    text,_=outlined('reRoute',402,284,224,textcolor,True)
    save(name,svg(lockup_width,420,nested(24,30,360,mark(color))+text))

parts=[f'<rect width="1200" height="820" fill="#FAFAF8"/>']
parts += [label('reRoute',64,72,36,INK,True),label('One input. Two outputs.',64,105,18)]
parts += [nested(64,150,380,icon())]
for x,bg,fg in [(534,'#ECECE9','#171717'),(862,'#222225','#FFFFFF')]:
    parts += [f'<rect x="{x}" y="150" width="274" height="200" rx="20" fill="{bg}"/>',nested(x+25,138,224,mark(fg))]
parts += [label('MONO / LIGHT',534,385,16),label('MONO / DARK',862,385,16)]
word,_=outlined('reRoute',534,504,112,INK,True);parts += [word]
parts += [f'<rect x="534" y="543" width="20" height="20" rx="5" fill="{ORANGE}"/>',label('Terracotta  #EF6A44',568,559,18)]
parts += [label('APP ICON / ACTUAL PIXEL SIZES',64,615,16)]
x=64
for n in (64,48,32,24,16):
    parts += [nested(x,646+(64-n)/2,n,icon()),label(str(n)+' px',x,746,15)]
    x+=106
parts += [label('MENU BAR',754,615,16),nested(758,659,44,mark()),nested(850,670,22,mark()),label('44 px / 2x',754,746,15),label('22 px / 1x',850,746,15)]
save('preview.svg',svg(1200,820,''.join(parts),'reRoute selected logo — final vector preview'))
subprocess.run(['magick','-background','none',str(ROOT/'preview.svg'),'-depth','8','PNG32:'+str(ROOT/'preview.png')],check=True)

iconset=ROOT/'reRoute.iconset';iconset.mkdir(exist_ok=True)
for n in (16,32,128,256,512):
    render('app-icon.svg',str(Path('reRoute.iconset')/f'icon_{n}x{n}.png'),n)
    render('app-icon.svg',str(Path('reRoute.iconset')/f'icon_{n}x{n}@2x.png'),n*2)
subprocess.run(['iconutil','-c','icns',str(iconset),'-o',str(ROOT/'reRoute.icns')],check=True)
(ROOT/'brand.json').write_text(json.dumps({'name':'reRoute','direction':'one-input-two-outputs','concept':1,'orange':ORANGE,'ink':INK,'master':'mark.svg','appIcon':'app-icon.svg','menuBar':['menu-bar.png','menu-bar@2x.png'],'wordmarkOutlined':True},indent=2)+'\n')
(ROOT/'README.md').write_text('''# reRoute — One to two\n\n用户选定的 1 号圆润分流款：左侧一个入口，右侧两个出口。\n\n- `mark.svg`：黑色纯矢量标志；`mark-orange.svg` / `mark-white.svg` 为固定色版本。\n- `app-icon.svg`：橙色底、白色标志，附 16–1024 px PNG。主色为 `#EF6A44`。\n- `menu-bar.png` / `menu-bar@2x.png`：22 / 44 px 黑色透明模板；白色版本用于深色预览。\n- `logo-horizontal*.svg`：横向组合标志，文字已转路径，无字体依赖。\n- `reRoute.icns` / `reRoute.iconset/`：macOS 图标交付。\n\n`preview.png` / `preview.svg` 展示彩色、单色和实际像素尺寸。\n\n图形使用闭合贝塞尔路径。`build-assets.py` 是导出脚本；修改轮廓后运行 `python3 branding/reroute-one-to-two/build-assets.py` 重新导出。文字轮廓来自 macOS 自带 Arial Bold，仅包含 reRoute 这个字标，不附带字体文件。\n''')
print(json.dumps({'directory':str(ROOT),'svgFiles':len(list(ROOT.glob('*.svg'))),'pngFiles':len(list(ROOT.glob('*.png'))),'macosIcon':(ROOT/'reRoute.icns').exists()}))
