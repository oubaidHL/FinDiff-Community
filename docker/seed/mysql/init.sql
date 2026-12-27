-- FinDiff demo dataset: a small "digital lending platform" with three
-- self-contained business modules, each a distinct foreign-key cluster, so
-- Schema Manager's "Suggest Groups" has something realistic to find:
--   1. Loan Origination   (tbl_loans, tbl_loan_payments, tbl_loan_status_history)
--   2. Risk & Compliance  (tbl_risk_tiers, tbl_credit_checks, tbl_compliance_flags)
--   3. Pricing & Rates    (tbl_param_rates, tbl_fee_schedule)
-- plus tbl_audit_log, deliberately standalone (no PK, no FK) to exercise the
-- diff engine's no-PK fallback and stay "Ungrouped".

-- ── Module 1: Loan Origination ─────────────────────────────────────────
CREATE TABLE tbl_loans (
    loan_id VARCHAR(20) PRIMARY KEY,
    customer_name VARCHAR(100),
    principal_amount NUMERIC(12,2),
    rate_code VARCHAR(20),
    status VARCHAR(20),
    opened_date DATE
);

INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES
    ('L1', 'Jane Doe',      25000.00, 'T1', 'ACTIVE',   '2026-01-15'),
    ('L2', 'Marcus Chen',   18000.00, 'T2', 'ACTIVE',   '2026-02-01'),
    ('L3', 'Amara Okafor',  42000.00, 'T3', 'PENDING',  '2026-02-20'),
    ('L4', 'Sofia Rossi',   12500.00, 'T1', 'ACTIVE',   '2026-03-05'),
    ('L5', 'David Kim',     31000.00, 'T4', 'CLOSED',   '2025-11-10'),
    ('L6', 'Priya Nair',    9000.00,  'T2', 'PENDING',  '2026-03-18');

CREATE TABLE tbl_loan_payments (
    payment_id VARCHAR(20) PRIMARY KEY,
    loan_id VARCHAR(20) REFERENCES tbl_loans(loan_id),
    amount NUMERIC(10,2),
    paid_date DATE
);

INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES
    ('P1', 'L1', 850.00, '2026-02-15'),
    ('P2', 'L1', 850.00, '2026-03-15'),
    ('P3', 'L2', 620.00, '2026-03-01'),
    ('P4', 'L4', 430.00, '2026-04-05'),
    ('P5', 'L5', 1100.00, '2025-12-10'),
    ('P6', 'L5', 1100.00, '2026-01-10'),
    ('P7', 'L5', 1100.00, '2026-02-10'),
    ('P8', 'L2', 620.00, '2026-04-01');

CREATE TABLE tbl_loan_status_history (
    history_id VARCHAR(20) PRIMARY KEY,
    loan_id VARCHAR(20) REFERENCES tbl_loans(loan_id),
    status VARCHAR(20),
    changed_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO tbl_loan_status_history (history_id, loan_id, status, changed_at) VALUES
    ('H1', 'L1', 'ACTIVE', '2026-01-15 09:00:00'),
    ('H2', 'L3', 'PENDING', '2026-02-20 11:30:00'),
    ('H3', 'L5', 'ACTIVE', '2025-11-10 10:00:00'),
    ('H4', 'L5', 'CLOSED', '2026-02-10 16:45:00'),
    ('H5', 'L6', 'PENDING', '2026-03-18 14:20:00');

-- ── Module 2: Risk & Compliance ─────────────────────────────────────────
CREATE TABLE tbl_risk_tiers (
    tier_id INT PRIMARY KEY,
    tier_name VARCHAR(50),
    min_score INT,
    max_score INT,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO tbl_risk_tiers (tier_id, tier_name, min_score, max_score) VALUES
    (1, 'Low Risk', 750, 850),
    (2, 'Medium Risk', 650, 749),
    (3, 'High Risk', 550, 649),
    (4, 'Very High Risk', 300, 549);

CREATE TABLE tbl_credit_checks (
    check_id VARCHAR(20) PRIMARY KEY,
    applicant_name VARCHAR(100),
    credit_score INT,
    tier_id INT REFERENCES tbl_risk_tiers(tier_id),
    checked_date DATE
);

INSERT INTO tbl_credit_checks (check_id, applicant_name, credit_score, tier_id, checked_date) VALUES
    ('C1', 'Jane Doe', 780, 1, '2026-01-14'),
    ('C2', 'Marcus Chen', 690, 2, '2026-01-30'),
    ('C3', 'Amara Okafor', 610, 3, '2026-02-19'),
    ('C4', 'Sofia Rossi', 805, 1, '2026-03-04'),
    ('C5', 'Priya Nair', 671, 2, '2026-03-17');

CREATE TABLE tbl_compliance_flags (
    flag_id VARCHAR(20) PRIMARY KEY,
    check_id VARCHAR(20) REFERENCES tbl_credit_checks(check_id),
    flag_type VARCHAR(50),
    resolved BOOLEAN DEFAULT FALSE
);

INSERT INTO tbl_compliance_flags (flag_id, check_id, flag_type, resolved) VALUES
    ('F1', 'C3', 'MANUAL_REVIEW', FALSE),
    ('F2', 'C5', 'INCOME_VERIFICATION', FALSE),
    ('F3', 'C2', 'ADDRESS_MISMATCH', TRUE);

-- ── Module 3: Pricing & Rates ────────────────────────────────────────────
CREATE TABLE tbl_param_rates (
    rate_code VARCHAR(20) PRIMARY KEY,
    rate_name VARCHAR(100),
    rate_value NUMERIC(10,2),
    effective_date DATE,
    is_active BOOLEAN DEFAULT TRUE
);

INSERT INTO tbl_param_rates (rate_code, rate_name, rate_value, effective_date, is_active) VALUES
    ('T1', 'Tier 1 Rate', 4.50, '2026-01-01', TRUE),
    ('T2', 'Tier 2 Rate', 5.25, '2026-01-01', TRUE),
    ('T3', 'Tier 3 Rate', 6.10, '2026-01-01', TRUE),
    ('T4', 'Tier 4 Rate', 6.85, '2026-02-01', TRUE),
    ('T5', 'Tier 5 Rate', 7.40, '2026-02-01', FALSE);

CREATE TABLE tbl_fee_schedule (
    fee_id VARCHAR(20) PRIMARY KEY,
    rate_code VARCHAR(20) REFERENCES tbl_param_rates(rate_code),
    fee_name VARCHAR(100),
    fee_amount NUMERIC(10,2)
);

INSERT INTO tbl_fee_schedule (fee_id, rate_code, fee_name, fee_amount) VALUES
    ('FE1', 'T1', 'Origination Fee', 150.00),
    ('FE2', 'T2', 'Origination Fee', 175.00),
    ('FE3', 'T3', 'Origination Fee', 210.00),
    ('FE4', 'T1', 'Late Payment Fee', 35.00);

-- ── Standalone: no primary key, no foreign key ──────────────────────────
-- Exercises the diff engine's no-PK fallback (identity = full-row hash) and
-- stays out of every "Suggest Groups" cluster since it references nothing.
CREATE TABLE tbl_audit_log (
    log_time TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    actor VARCHAR(50),
    action VARCHAR(100)
);

INSERT INTO tbl_audit_log (actor, action) VALUES
    ('system', 'nightly batch completed'),
    ('jsmith', 'updated TBL_PARAM_RATES'),
    ('system', 'compliance scan completed');
