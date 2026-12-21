#!/usr/bin/env python3
"""Normalize the approved design master to the application's 44-unit SVG grid."""
from pathlib import Path
import re,xml.etree.ElementTree as ET
from fontTools.svgLib.path import parse_path
from fontTools.pens.recordingPen import RecordingPen
from fontTools.pens.transformPen import TransformPen
root=Path(__file__).resolve().parents[2]
master=root/'branding/reroute-one-to-two/mark.svg'
path=ET.parse(master).getroot().find('{http://www.w3.org/2000/svg}path')
assert path is not None
matrix=[float(x) for x in re.findall(r'-?\d+(?:\.\d+)?',path.get('transform','matrix(1 0 0 1 0 0)'))]
assert len(matrix)==6
scale=44/1024
pen=RecordingPen();parse_path(path.get('d'),TransformPen(pen,tuple(x*scale for x in matrix)))
commands=[]
for op,points in pen.value:
 letter={'moveTo':'M','lineTo':'L','curveTo':'C','closePath':'Z'}[op]
 commands.append(letter+' '+' '.join(f'{v:.6f}' for p in points for v in p))
svg='<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 44 44"><path fill="currentColor" d="'+' '.join(commands)+'"/></svg>\n'
for name in ['build/icon/reroute.svg','build/icon/reroute-small.svg']:(root/name).write_text(svg)
print('Synchronized the approved one-input, two-output mark.')
