import json
from datetime import UTC, datetime

from ceap_jobs.logmine.formats import detect_format, parse_line
from ceap_jobs.logmine.masks import mask_line
from ceap_jobs.logmine.params import extract_params, hash_personal, rule_name
from ceap_jobs.logmine.sample import HASH_RANGE, allocate, thresholds
from ceap_jobs.logmine.state import dump_state, load_miner, template_id, templates
from ceap_jobs.personal.hash import hash_value

KEY = b"test-key"


def test_masks_type_each_variable_part() -> None:
    masked, values = mask_line(
        "Receiving block blk_-160899 src: /10.250.19.102:54106 dest: /data/a/b mail bob@x.org"
    )
    assert masked == "Receiving block blk_<NUM> src: /<IP>:<NUM> dest: <PATH> mail <EMAIL>"
    assert [k for k, _ in values] == ["NUM", "IP", "NUM", "PATH", "EMAIL"]
    assert values[1] == ("IP", "10.250.19.102")


def test_masks_hex_uuid_and_plain_words() -> None:
    masked, _ = mask_line("id 3fa85f64-5717-4562-b3fc-2c963f66afa6 at 0x1f2e and deadbeef01 v2 ok")
    assert masked == "id <UUID> at <HEX> and <HEX> v2 ok"
    assert mask_line("Accepted password for alice")[0] == "Accepted password for alice"


def test_detects_the_format_of_each_kind() -> None:
    assert detect_format(['{"msg": "hi", "level": "info"}'] * 3) == "jsonl"
    assert (
        detect_format(["<34>1 2026-01-02T03:04:05Z host1 sshd 42 ID1 - Failed login"])
        == "syslog5424"
    )
    assert detect_format(["<13>Feb  5 17:32:18 host2 sshd[99]: Accepted password"]) == "syslog3164"
    assert detect_format(["081109 203518 148 INFO dfs.DataNode: Receiving block"]) == "plain"
    assert detect_format([]) == "plain"


def test_parses_times_hosts_and_levels() -> None:
    p = parse_line("081109 203518 148 INFO dfs.DataNode$PacketResponder: Received", "plain", 2026)
    assert p.time == datetime(2008, 11, 9, 20, 35, 18, tzinfo=UTC)
    assert (p.level, p.content) == ("INFO", "dfs.DataNode$PacketResponder: Received")
    p = parse_line("2026-03-01 10:00:00,123 WARN disk low", "plain", 2026)
    assert (p.level, p.content, p.time) == (
        "WARN",
        "disk low",
        datetime(2026, 3, 1, 10, tzinfo=UTC),
    )
    p = parse_line(
        "<34>1 2026-01-02T03:04:05Z host1 sshd 42 ID1 - Failed login", "syslog5424", 2026
    )
    assert (p.host, p.app, p.level, p.content) == ("host1", "sshd", "CRIT", "Failed login")
    p = parse_line("<13>Feb  5 17:32:18 host2 sshd[99]: Accepted", "syslog3164", 2026)
    assert (p.host, p.app, p.time) == (
        "host2",
        "sshd",
        datetime(2026, 2, 5, 17, 32, 18, tzinfo=UTC),
    )
    doc = {"time": "2026-01-01T00:00:00Z", "msg": "paid", "level": "info", "event": "pay"}
    line = json.dumps({**doc, "user": "u1"})
    p = parse_line(line, "jsonl", 2026)
    assert (p.content, p.level, p.event, p.fields) == ("paid", "INFO", "pay", {"user": "u1"})
    assert parse_line("not json", "jsonl", 2026).content == "not json"


def test_sample_gives_each_stratum_its_floor_then_shares_the_rest() -> None:
    got = allocate({("a", "d1"): 10, ("b", "d1"): 1_000, ("c", "d1"): 0}, 100)
    assert got[("a", "d1")] == 10
    assert got[("b", "d1")] == 90
    assert ("c", "d1") not in got


def test_sample_stays_under_the_cap_for_1_10_and_10000_strata() -> None:
    for n in (1, 10, 10_000):
        counts = {(f"s{i}", "d"): 500 + i for i in range(n)}
        got = allocate(counts, 1_000_000)
        assert sum(got.values()) <= 1_000_000
        assert all(
            v >= min(c, 1_000_000 // n)
            for (k, c), v in zip(counts.items(), got.values(), strict=True)
        )
    assert thresholds({("a", "d"): 10}, 100)[("a", "d")] == HASH_RANGE


def test_params_align_with_the_template_and_hash_personal_values() -> None:
    masked, values = mask_line("login from 10.0.0.1 user bob ok")
    params = extract_params("login from <IP> user <*> ok", masked, values)
    assert params == [("IP", "10.0.0.1"), ("*", "bob")]
    hashed = hash_personal(params, KEY)
    assert hashed[0] == ("IP", hash_value(KEY, "ip", "10.0.0.1"))
    assert hashed[1] == ("*", "bob")
    assert rule_name("x" * 200) == "x" * 80


def test_a_generalised_template_keeps_its_id_through_the_saved_state() -> None:
    miner = load_miner(None)
    first = miner.add_log_message("open file <PATH> for alice")
    miner.add_log_message("open file <PATH> for bob")
    state = dump_state(miner)
    again = load_miner(state)
    assert (
        template_id(again.match("open file <PATH> for carol", "fallback"))
        == f"t{first['cluster_id']}"
    )
    assert templates(again) == {"t1": "open file <PATH> for <*>"}
    assert template_id(again.match("nothing like it", "fallback")) == "other"


def test_thresholds_pick_more_than_the_take_so_the_cap_step_trims_to_it() -> None:
    thr = thresholds({("a", "d"): 1_000_000}, 1000)[("a", "d")]
    assert thr == HASH_RANGE * 1216 // 1_000_000


def test_syslog_structured_data_becomes_fields_and_its_event_the_event() -> None:
    line = (
        '<11>1 2025-03-02T10:00:00Z bts-c07 netmon 77 - [net cell="C07" event="CALL_DROP"] dropped'
    )
    p = parse_line(line, "syslog5424", 2025)
    assert (p.event, p.fields, p.content, p.level) == (
        "CALL_DROP",
        {"cell": "C07"},
        "dropped",
        "ERROR",
    )
