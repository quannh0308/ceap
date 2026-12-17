import argparse
import sys
from pathlib import Path

from ceap_jobs.data.bank import write_bank
from ceap_jobs.data.fixtures import generate_fixtures
from ceap_jobs.data.online_retail import CSV_NAME, convert_online_retail, download_online_retail
from ceap_jobs.data.synthetic import DEFAULT_GAP_SHARE, DEFAULT_ROWS, write_synthetic
from ceap_jobs.data.telco import write_telco


def main(argv: list[str]) -> None:
    parser = argparse.ArgumentParser(prog="python -m ceap_jobs.data")
    commands = parser.add_subparsers(dest="command", required=True)
    fixtures = commands.add_parser("fixtures", help="write the seeded synthetic fixtures")
    fixtures.add_argument("out_dir", type=Path)
    fixtures.add_argument("--seed", type=int, default=42)
    bank = commands.add_parser("bank", help="write the seeded synthetic bank tables")
    bank.add_argument("out_dir", type=Path)
    bank.add_argument("--seed", type=int, default=42)
    telco = commands.add_parser("telco", help="write the seeded dated telco tables and network log")
    telco.add_argument("out_dir", type=Path)
    telco.add_argument("--seed", type=int, default=42)
    retail = commands.add_parser("online-retail", help="download UCI Online Retail II as one CSV")
    retail.add_argument("out_dir", type=Path)
    synthetic = commands.add_parser("synthetic", help="write a catalog dataset of a chosen size")
    synthetic.add_argument("out_file", type=Path, help="the CSV file to write")
    synthetic.add_argument("--rows", type=int, default=DEFAULT_ROWS)
    synthetic.add_argument("--gap-share", type=float, default=DEFAULT_GAP_SHARE)
    synthetic.add_argument("--seed", type=int, default=42)
    args = parser.parse_args(argv)
    if args.command == "synthetic":
        gaps = write_synthetic(args.out_file, args.rows, args.gap_share, args.seed)
        print(f"{args.out_file} {args.rows} rows {gaps} gaps")
        return
    if args.command == "bank":
        for path in write_bank(args.out_dir, args.seed):
            print(path)
        return
    if args.command == "telco":
        for path in write_telco(args.out_dir, args.seed):
            print(path)
        return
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
