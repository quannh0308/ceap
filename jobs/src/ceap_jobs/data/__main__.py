import argparse
import sys
from pathlib import Path

from ceap_jobs.data.fixtures import generate_fixtures


def main(argv: list[str]) -> None:
    parser = argparse.ArgumentParser(prog="python -m ceap_jobs.data")
    commands = parser.add_subparsers(dest="command", required=True)
    fixtures = commands.add_parser("fixtures", help="write the seeded synthetic fixtures")
    fixtures.add_argument("out_dir", type=Path)
    fixtures.add_argument("--seed", type=int, default=42)
    args = parser.parse_args(argv)
    for path in generate_fixtures(args.out_dir, args.seed):
        print(path)


if __name__ == "__main__":
    main(sys.argv[1:])
