import argparse
import sys
from pathlib import Path

from ceap_jobs.data.fixtures import generate_fixtures
from ceap_jobs.data.online_retail import CSV_NAME, convert_online_retail, download_online_retail


def main(argv: list[str]) -> None:
    parser = argparse.ArgumentParser(prog="python -m ceap_jobs.data")
    commands = parser.add_subparsers(dest="command", required=True)
    fixtures = commands.add_parser("fixtures", help="write the seeded synthetic fixtures")
    fixtures.add_argument("out_dir", type=Path)
    fixtures.add_argument("--seed", type=int, default=42)
    retail = commands.add_parser("online-retail", help="download UCI Online Retail II as one CSV")
    retail.add_argument("out_dir", type=Path)
    args = parser.parse_args(argv)
    if args.command == "fixtures":
        for path in generate_fixtures(args.out_dir, args.seed):
            print(path)
        return
    workbook = download_online_retail(args.out_dir)
    out_csv = args.out_dir / CSV_NAME
    rows = convert_online_retail(workbook, out_csv)
    print(f"{out_csv} {rows} rows")


if __name__ == "__main__":
    main(sys.argv[1:])
