#!/usr/bin/env python3
"""Derive a release version and notes from commits between tags."""

import argparse
import re
import subprocess
import sys
from dataclasses import dataclass

CONVENTIONAL = re.compile(r"^(?P<type>[a-z][a-z0-9-]*)(?:\((?P<scope>[^)]+)\))?(?P<breaking>!)?: (?P<description>.+)$")
SEMVER = re.compile(r"^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")
RELEASE_AS = re.compile(r"(?im)^Release-As:\s*(v?\d+\.\d+\.\d+)\s*$")
IMPORTANT = re.compile(r"(?im)^Important:\s*(.+?)\s*$")
BREAKING = re.compile(r"(?im)^BREAKING CHANGE:\s*(.+?)\s*$")


@dataclass(frozen=True)
class Commit:
    sha: str
    subject: str
    body: str


@dataclass(frozen=True)
class ParsedCommit:
    sha: str
    kind: str
    scope: str
    description: str
    breaking: bool
    important: tuple[str, ...]


def parse_commit(commit: Commit) -> ParsedCommit | None:
    match = CONVENTIONAL.fullmatch(commit.subject)
    if match is None:
        return None
    body = commit.body
    return ParsedCommit(
        sha=commit.sha[:8],
        kind=match["type"],
        scope=match["scope"] or "",
        description=match["description"],
        breaking=bool(match["breaking"]) or bool(BREAKING.search(body)),
        important=tuple(IMPORTANT.findall(body)),
    )


def semver(value: str) -> tuple[int, int, int]:
    match = SEMVER.fullmatch(value)
    if match is None:
        raise ValueError(f"invalid semantic version: {value}")
    return tuple(map(int, match.groups()))


def next_version(previous: str | None, commits: list[Commit]) -> str:
    parsed = [parse_commit(commit) for commit in commits]
    release_as = {
        version
        for commit in commits
        for version in RELEASE_AS.findall(commit.body)
    }
    if len(release_as) > 1:
        raise ValueError("commits contain conflicting Release-As trailers")
    if release_as:
        version = next(iter(release_as))
        semver(version)
        return "v" + version.removeprefix("v")

    recognized = [commit for commit in parsed if commit is not None]
    if not recognized:
        raise ValueError("no conventional commits or Release-As trailer found")

    major = any(commit.breaking for commit in recognized)
    minor = any(commit.kind == "feat" for commit in recognized)
    patch = any(commit.kind in {"fix", "perf", "revert"} for commit in recognized)
    if not (major or minor or patch):
        raise ValueError("no releasable conventional commits found")

    major_version, minor_version, patch_version = semver(previous or "0.0.0")
    if major:
        major_version, minor_version, patch_version = major_version + 1, 0, 0
    elif minor:
        minor_version, patch_version = minor_version + 1, 0
    else:
        patch_version += 1
    return f"v{major_version}.{minor_version}.{patch_version}"


def release_notes(tag: str, previous: str | None, commits: list[Commit]) -> str:
    expected = next_version(previous, commits)
    if tag != expected:
        raise ValueError(f"tag {tag} does not match the derived version {expected}")

    parsed = [
        item
        for commit in commits
        if (item := parse_commit(commit)) is not None
        and not (item.kind == "chore" and item.scope == "release")
    ]
    important = [note for commit in parsed for note in commit.important]
    sections = (
        ("Features", {"feat"}),
        ("Fixes and performance", {"fix", "perf", "revert"}),
        ("Other changes", {commit.kind for commit in parsed} - {"feat", "fix", "perf", "revert"}),
    )

    lines = [f"# {tag}", ""]
    if important:
        lines.extend(["## Important", ""])
        lines.extend(f"- {note}" for note in important)
        lines.append("")
    for title, kinds in sections:
        entries = [commit for commit in parsed if commit.kind in kinds]
        if not entries:
            continue
        lines.extend([f"## {title}", ""])
        for commit in entries:
            scope = f"**{commit.scope}:** " if commit.scope else ""
            breaking = "**BREAKING:** " if commit.breaking else ""
            lines.append(f"- {breaking}{scope}{commit.description} (`{commit.sha}`)")
        lines.append("")
    return "\n".join(lines).rstrip() + "\n"


def read_commits(tag: str, previous: str | None) -> list[Commit]:
    revision = f"{previous}..{tag}" if previous else tag
    result = subprocess.run(
        ["git", "log", f"--format=%H%x00%s%x00%b%x00", revision],
        check=True,
        capture_output=True,
        text=True,
    )
    fields = result.stdout.rstrip().split("\0")
    if fields and fields[-1] == "":
        fields.pop()
    if len(fields) % 3:
        raise ValueError("git returned malformed commit records")
    return [
        Commit(fields[index].strip(), fields[index + 1].strip(), fields[index + 2].strip())
        for index in range(0, len(fields), 3)
    ]


def previous_tag(tag: str) -> str | None:
    result = subprocess.run(
        ["git", "describe", "--tags", "--abbrev=0", f"{tag}^"],
        check=False,
        capture_output=True,
        text=True,
    )
    return result.stdout.strip() if result.returncode == 0 else None


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tag", required=True, help="release tag to validate")
    args = parser.parse_args(argv)
    try:
        previous = previous_tag(args.tag)
        notes = release_notes(args.tag, previous, read_commits(args.tag, previous))
    except (OSError, subprocess.CalledProcessError, ValueError) as err:
        print(f"release notes: {err}", file=sys.stderr)
        return 1
    sys.stdout.write(notes)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
