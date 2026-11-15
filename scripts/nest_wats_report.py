#!/usr/bin/env python3
"""Post-process WATS report HTML to nest SequenceCall groups by phase.

Transforms flat groups like:
  Pipeline > Setup, FCT > Setup, FCT > BLE Radio, ...

Into nested hierarchy:
  Setup (parent)
    └── Pipeline > Setup
  FCT (parent)
    ├── Setup
    ├── BLE Radio
    └── ...
"""
import json
import re
import sys


def find_sample_data(html):
    idx = html.find("SAMPLE_DATA = ")
    if idx < 0:
        return None, -1, -1
    s = idx + len("SAMPLE_DATA = ")
    depth = 0
    in_str = False
    esc = False
    end = s
    for i in range(s, len(html)):
        c = html[i]
        if esc:
            esc = False
            continue
        if c == "\\":
            esc = True
            continue
        if c == '"':
            in_str = not in_str
            continue
        if in_str:
            continue
        if c == "{":
            depth += 1
        elif c == "}":
            depth -= 1
            if depth == 0:
                end = i + 1
                break
    return json.loads(html[s:end]), s, end


PHASE_ORDER = ["Setup", "Provision", "FCT", "System", "Flash Golden", "Teardown"]
PHASE_ALIASES = {"Pipeline > Setup": "Setup", "Pipeline > Teardown": "Teardown"}


def phase_of(group_name):
    if group_name in PHASE_ALIASES:
        return PHASE_ALIASES[group_name]
    parts = group_name.split(" > ", 1)
    return parts[0] if len(parts) == 2 else group_name


def sub_name(group_name):
    if group_name in PHASE_ALIASES:
        return PHASE_ALIASES[group_name]
    parts = group_name.split(" > ", 1)
    return parts[1] if len(parts) == 2 else group_name


def nest_steps(steps):
    phases = {}
    phase_list = []
    for step in steps:
        name = step.get("name", "")
        ph = phase_of(name)
        if ph not in phases:
            phases[ph] = []
            phase_list.append(ph)
        phases[ph].append(step)

    ordered = []
    for ph in PHASE_ORDER:
        if ph in phases:
            ordered.append(ph)
    for ph in phase_list:
        if ph not in ordered:
            ordered.append(ph)

    nested = []
    for ph in ordered:
        children = phases[ph]
        if len(children) == 1 and phase_of(children[0]["name"]) == ph:
            child = children[0]
            if sub_name(child["name"]) == child["name"]:
                nested.append(child)
                continue
            parent = {
                "name": ph,
                "type": "SequenceCall",
                "stepTime": child.get("stepTime", "0.0"),
                "status": child.get("status", "Done"),
                "startDateTime": child.get("startDateTime", ""),
                "children": child.get("children", []),
            }
            nested.append(parent)
        else:
            worst = "Passed"
            total_time = 0.0
            start = ""
            for c in children:
                st = c.get("status", "Passed")
                if st == "Failed":
                    worst = "Failed"
                elif st == "Skipped" and worst == "Passed":
                    worst = "Skipped"
                try:
                    total_time += float(c.get("stepTime", "0"))
                except (ValueError, TypeError):
                    pass
                if not start and c.get("startDateTime"):
                    start = c["startDateTime"]

            renamed = []
            for c in children:
                rc = dict(c)
                rc["name"] = sub_name(c["name"])
                renamed.append(rc)

            parent = {
                "name": ph,
                "type": "SequenceCall",
                "stepTime": f"{total_time:.1f}",
                "status": worst,
                "startDateTime": start,
                "children": renamed,
            }
            nested.append(parent)

    return nested


def calc_step_counts(steps):
    total = {"Passed": 0, "Failed": 0, "Skipped": 0}
    for step in steps:
        if step.get("type") == "SequenceCall":
            for child in step.get("children", []):
                if child.get("type") == "SequenceCall":
                    sub = calc_step_counts([child])
                    for k in total:
                        total[k] += sub[k]
                else:
                    st = child.get("status", "Done")
                    if st in total:
                        total[st] += 1
        else:
            st = step.get("status", "Done")
            if st in total:
                total[st] += 1
    return total


def main():
    if len(sys.argv) < 2:
        print("Usage: nest_wats_report.py <report.html>", file=sys.stderr)
        sys.exit(1)

    path = sys.argv[1]
    with open(path) as f:
        html = f.read()

    data, start, end = find_sample_data(html)
    if data is None:
        print("SAMPLE_DATA not found", file=sys.stderr)
        sys.exit(1)

    modified = False
    for sg in data.get("stepGroups", []):
        steps = sg.get("steps", [])
        if not steps:
            continue
        has_separator = any(" > " in s.get("name", "") for s in steps)
        if not has_separator:
            continue
        sg["steps"] = nest_steps(steps)
        modified = True

    if not modified:
        print("No hierarchy to nest", file=sys.stderr)
        sys.exit(0)

    new_json = json.dumps(data, separators=(",", ":"))
    new_html = html[:start] + new_json + html[end:]

    with open(path, "w") as f:
        f.write(new_html)

    counts = {"Passed": 0, "Failed": 0, "Skipped": 0}
    for sg in data.get("stepGroups", []):
        c = calc_step_counts(sg.get("steps", []))
        for k in counts:
            counts[k] += c[k]
    n_phases = sum(len(sg.get("steps", [])) for sg in data.get("stepGroups", []))
    print(f"Nested {n_phases} phases ({counts['Passed']}P/{counts['Failed']}F/{counts['Skipped']}S)")


if __name__ == "__main__":
    main()
