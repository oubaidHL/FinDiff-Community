#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Wires FinDiff up against the seeded "digital lending platform" demo data
(docker/seed/postgres/init.sql) end-to-end: registers the database, maps
every table into its business module via Table Groups (using the real
foreign keys the seed data already has), takes a baseline snapshot, applies
a batch of realistic changes, and takes a second snapshot — so Schema
Manager, Diff Timeline, and Drift View all have something real to look at
immediately after running this.

Safe to re-run: existing databases/groups/mappings are reused rather than
duplicated, and the mutation SQL is idempotent.

Usage:
    docker compose -f docker-compose.dev.yml up -d postgres
    export FINDIFF_ADMIN_PASSWORD=... # whatever you set at first run
    python3 docker/scripts/demo_setup.py
"""

import http.cookiejar
import json
import os
import random
import subprocess
import sys
import time
import urllib.error
import urllib.request

FINDIFF_URL = os.environ.get("FINDIFF_URL", "http://localhost:8080")
ADMIN_USER = os.environ.get("FINDIFF_ADMIN_USERNAME", "admin")
ADMIN_PASS = os.environ.get("FINDIFF_ADMIN_PASSWORD")
PG_CONN = os.environ.get(
    "DEMO_PG_CONN", "postgres://postgres:findiff@localhost:5433/findiff_demo?sslmode=disable"
)
PG_CONTAINER = os.environ.get("DEMO_PG_CONTAINER", "findiff-postgres-1")

if not ADMIN_PASS:
    sys.exit("Set FINDIFF_ADMIN_PASSWORD to your FinDiff admin password before running this.")

cookie_jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cookie_jar))


def api(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(FINDIFF_URL + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    try:
        with opener.open(req) as resp:
            raw = resp.read()
            return json.loads(raw) if raw else None
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"{method} {path} -> {e.code}: {e.read().decode()}") from e


def find_or_create_database():
    dbs = api("GET", "/api/databases")
    for d in dbs:
        if d["name"] == "Demo Postgres":
            print(f"  reusing existing database registration ({d['id']})")
            return d["id"]
    result = api(
        "POST",
        "/api/databases",
        {
            "name": "Demo Postgres",
            "engine_type": "postgres",
            "connection_string": PG_CONN,
            "snapshot_interval_seconds": 300,
        },
    )
    print(f"  registered new database ({result['id']})")
    return result["id"]


def find_or_create_group(db_id, name, description, existing_groups):
    for g in existing_groups:
        if g["name"] == name:
            return g["id"]
    result = api("POST", f"/api/databases/{db_id}/groups", {"name": name, "description": description})
    existing_groups.append({"id": result["id"], "name": name})
    return result["id"]


# raw_table_name -> (business_label, description)
TABLE_INFO = {
    "public.tbl_loans": ("Loans", "Active and historical loan records."),
    "public.tbl_loan_payments": ("Loan Payments", "Payments received against a loan."),
    "public.tbl_loan_status_history": ("Loan Status History", "Audit trail of loan status transitions."),
    "public.tbl_risk_tiers": ("Risk Tiers", "Score bands used for underwriting decisions."),
    "public.tbl_credit_checks": ("Credit Checks", "Credit bureau checks performed on applicants."),
    "public.tbl_compliance_flags": ("Compliance Flags", "Flags raised during compliance review."),
    "public.tbl_param_rates": ("Interest Rates", "Tier-based interest rate configuration."),
    "public.tbl_fee_schedule": ("Fee Schedule", "Fees associated with each rate tier."),
    "public.tbl_audit_log": ("Audit Log", "System audit trail (no primary key)."),
}

# A cluster is named by whichever "anchor" table it contains.
GROUP_NAMES = [
    ("public.tbl_loans", "Loan Origination", "Loan records, payments, and status history."),
    ("public.tbl_risk_tiers", "Risk & Compliance", "Credit checks, risk scoring, and compliance flags."),
    ("public.tbl_param_rates", "Pricing & Rates", "Interest rates and associated fee schedules."),
]


def name_cluster(cluster):
    for anchor, name, desc in GROUP_NAMES:
        if anchor in cluster:
            return name, desc
    fallback = cluster[0].split(".")[-1]
    return f"{fallback} module", f"Auto-suggested from foreign keys linking {len(cluster)} tables."


def run_psql(sql):
    subprocess.run(
        ["docker", "exec", PG_CONTAINER, "psql", "-U", "postgres", "-d", "findiff_demo", "-c", sql],
        check=True,
        stdout=subprocess.DEVNULL,
    )


def main():
    print("1. Logging in...")
    api("POST", "/api/auth/login", {"username": ADMIN_USER, "password": ADMIN_PASS})

    print("2. Registering Demo Postgres...")
    db_id = find_or_create_database()

    print("3. Scanning schema...")
    tables = api("GET", f"/api/databases/{db_id}/metadata")
    print(f"   found {len(tables)} tables")

    print("4. Suggesting groups from foreign keys and mapping every table...")
    clusters = api("GET", f"/api/databases/{db_id}/suggest-groups")
    existing_groups = api("GET", f"/api/databases/{db_id}/groups")
    grouped_tables = set()

    for cluster in clusters:
        name, desc = name_cluster(cluster)
        group_id = find_or_create_group(db_id, name, desc, existing_groups)
        for raw_name in cluster:
            label, description = TABLE_INFO.get(raw_name, (raw_name, ""))
            api(
                "PUT",
                f"/api/databases/{db_id}/table-mappings/{raw_name}",
                {
                    "business_label": label,
                    "category_position": name,
                    "description": description,
                    "is_monitored": True,
                    "group_id": group_id,
                },
            )
            grouped_tables.add(raw_name)
        print(f"   {name}: {', '.join(t.split('.')[-1] for t in cluster)}")

    # Anything not in a cluster (just tbl_audit_log, by design) still gets
    # mapped and monitored, just left ungrouped.
    for t in tables:
        raw_name = (t["SchemaName"] + "." + t["TableName"]) if t["SchemaName"] else t["TableName"]
        if raw_name in grouped_tables:
            continue
        label, description = TABLE_INFO.get(raw_name, (raw_name, ""))
        api(
            "PUT",
            f"/api/databases/{db_id}/table-mappings/{raw_name}",
            {
                "business_label": label,
                "category_position": "Audit",
                "description": description,
                "is_monitored": True,
            },
        )
        print(f"   Ungrouped: {raw_name.split('.')[-1]}")

    print("5. Taking baseline snapshot...")
    baseline = api("POST", f"/api/databases/{db_id}/snapshot")
    for r in baseline:
        print(f"   {r['table_name']}: {r['row_count']} row(s) captured")

    print("6. Applying realistic changes across all three modules...")
    mutations = [
        ("Pricing & Rates: Tier 2 rate increased 5.25% -> 5.75%",
         "UPDATE tbl_param_rates SET rate_value = 5.75 WHERE rate_code = 'T2';"),
        ("Loan Origination: loan L3 approved (PENDING -> ACTIVE)",
         "UPDATE tbl_loans SET status = 'ACTIVE' WHERE loan_id = 'L3';"),
        ("Loan Origination: new payment recorded on L2",
         "INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) "
         "VALUES ('P9','L2',620.00,'2026-05-01') ON CONFLICT (payment_id) DO NOTHING;"),
        ("Risk & Compliance: manual-review flag resolved",
         "UPDATE tbl_compliance_flags SET resolved = TRUE WHERE flag_id = 'F1';"),
        ("Pricing & Rates: late-payment fee removed",
         "DELETE FROM tbl_fee_schedule WHERE fee_id = 'FE4';"),
        ("Risk & Compliance: new credit check performed",
         "INSERT INTO tbl_credit_checks (check_id, applicant_name, credit_score, tier_id, checked_date) "
         "VALUES ('C6','Omar Haddad',742,2,'2026-04-02') ON CONFLICT (check_id) DO NOTHING;"),
    ]

    # The fixed mutations above only produce a diff the *first* time this
    # script runs against a given seed. These two are randomized/unique each
    # run so re-running always has something fresh to show in Diff Timeline.
    dynamic_payment_id = f"P{int(time.time())}"
    dynamic_amount = round(random.uniform(400, 900), 2)
    mutations.append((
        f"Loan Origination: new payment {dynamic_payment_id} recorded on L1 (${dynamic_amount})",
        f"INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) "
        f"VALUES ('{dynamic_payment_id}','L1',{dynamic_amount},CURRENT_DATE);",
    ))
    dynamic_bump = round(random.uniform(0.05, 0.30), 2)
    mutations.append((
        f"Pricing & Rates: Tier 3 rate nudged by +{dynamic_bump}",
        f"UPDATE tbl_param_rates SET rate_value = rate_value + {dynamic_bump} WHERE rate_code = 'T3';",
    ))
    for description, sql in mutations:
        run_psql(sql)
        print(f"   {description}")

    print("7. Taking second snapshot (this is where the diffs appear)...")
    result = api("POST", f"/api/databases/{db_id}/snapshot")
    total_diffs = 0
    for r in result:
        if r["diff_count"] > 0:
            print(f"   {r['table_name']}: {r['diff_count']} change(s) detected")
            total_diffs += r["diff_count"]

    print()
    print(f"Done — {total_diffs} diff event(s) across {len([r for r in result if r['diff_count'] > 0])} table(s).")
    print(f"Open {FINDIFF_URL.replace('8080', '5174')} and check:")
    print("  - Schema Manager: 3 groups (Loan Origination, Risk & Compliance, Pricing & Rates)")
    print("  - Diff Timeline: colored change cards for everything mutated above")
    print("  - Drift View: register a second database pointing at a different schema/DB to compare")
    print()
    print("Re-run this script anytime for a fresh round of changes to look at.")


if __name__ == "__main__":
    main()
