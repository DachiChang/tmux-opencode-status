"""csvstat: print quick statistics for a numeric CSV column."""

import argparse
import csv
import statistics
import sys


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("file")
    parser.add_argument("--column", required=True)
    args = parser.parse_args()

    with open(args.file, newline="") as f:
        values = [float(row[args.column]) for row in csv.DictReader(f)]

    print(f"count  {len(values)}")
    print(f"mean   {statistics.mean(values):.2f}")
    print(f"median {statistics.median(values):.2f}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
