"""Tests for the request ceiling.

`DOC_WORKER_MAX_BYTES` is written by the compose files the way the deployment
writes every other limit ("60MiB"), which the worker used to int() straight —
crashing on boot. These tests pin the parsing so the two spellings an operator
may use keep working.
"""

from __future__ import annotations

from app.main import DEFAULT_MAX_BYTES, parse_size


def test_reads_the_unit_suffixes_the_deployment_uses() -> None:
    assert parse_size("60MiB", 1) == 60 << 20
    assert parse_size("24MiB", 1) == 24 << 20
    assert parse_size("8MB", 1) == 8 << 20
    assert parse_size("512KiB", 1) == 512 << 10
    assert parse_size("1gib", 1) == 1 << 30


def test_a_bare_number_stays_plain_bytes() -> None:
    assert parse_size("1024", 1) == 1024
    assert parse_size(" 2048 ", 1) == 2048


def test_unreadable_values_fall_back_instead_of_failing_to_boot() -> None:
    assert parse_size("", 7) == 7
    assert parse_size("шестьдесят", 7) == 7
    assert parse_size("60 световых лет", 7) == 7


def test_the_default_is_the_documented_sixty_mebibytes() -> None:
    assert DEFAULT_MAX_BYTES == 60 << 20
