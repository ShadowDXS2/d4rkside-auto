#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
# PipeWire's bluez5 ModemManager link never sets a call's index, so every
# call is reported to the car as index 0 in +CLCC. HFP numbers calls from 1.
# Give each new call the lowest free index from 1 up, before it joins the list.
import sys

path = sys.argv[1]
src = open(path).read()
MARK = "d4rkside: HFP call index"
if MARK in src:
    sys.exit(0)
anchor = "\t\tspa_list_append(&this->call_list, &call_object->link);\n"
if src.count(anchor) != 1:
    sys.exit("mm-call-index: anchor not found once in " + path)
fix = (
    "\t\t{\n"
    "\t\t\t/* " + MARK + ": 1-based and unique, as +CLCC needs */\n"
    "\t\t\tstruct call *c;\n"
    "\t\t\tunsigned int idx = 1;\n"
    "\t\t\tbool taken;\n"
    "\t\t\tdo {\n"
    "\t\t\t\ttaken = false;\n"
    "\t\t\t\tspa_list_for_each(c, &this->call_list, link) {\n"
    "\t\t\t\t\tif (c->index == idx) {\n"
    "\t\t\t\t\t\ttaken = true;\n"
    "\t\t\t\t\t\tidx++;\n"
    "\t\t\t\t\t\tbreak;\n"
    "\t\t\t\t\t}\n"
    "\t\t\t\t}\n"
    "\t\t\t} while (taken);\n"
    "\t\t\tcall_object->index = idx;\n"
    "\t\t}\n"
)
open(path, "w").write(src.replace(anchor, fix + anchor))
print("patched call index")
