-- the image runs this as SYS in the root container; the demo user lives in the pluggable database
ALTER SESSION SET CONTAINER = FREEPDB1;
ALTER SESSION SET CURRENT_SCHEMA = findiff;

-- ── Module 1: Loan Origination ─────────────────────────────────────────
CREATE TABLE tbl_loans (
    loan_id VARCHAR2(20) PRIMARY KEY,
    customer_name VARCHAR2(100),
    principal_amount NUMBER(12,2),
    rate_code VARCHAR2(20),
    status VARCHAR2(20),
    opened_date DATE
);

INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES ('L1', 'Jane Doe', 25000.00, 'T1', 'ACTIVE', DATE '2026-01-15');
INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES ('L2', 'Marcus Chen', 18000.00, 'T2', 'ACTIVE', DATE '2026-02-01');
INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES ('L3', 'Amara Okafor', 42000.00, 'T3', 'PENDING', DATE '2026-02-20');
INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES ('L4', 'Sofia Rossi', 12500.00, 'T1', 'ACTIVE', DATE '2026-03-05');
INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES ('L5', 'David Kim', 31000.00, 'T4', 'CLOSED', DATE '2025-11-10');
INSERT INTO tbl_loans (loan_id, customer_name, principal_amount, rate_code, status, opened_date) VALUES ('L6', 'Priya Nair', 9000.00, 'T2', 'PENDING', DATE '2026-03-18');

CREATE TABLE tbl_loan_payments (
    payment_id VARCHAR2(20) PRIMARY KEY,
    loan_id VARCHAR2(20) REFERENCES tbl_loans(loan_id),
    amount NUMBER(10,2),
    paid_date DATE
);

INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P1', 'L1', 850.00, DATE '2026-02-15');
INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P2', 'L1', 850.00, DATE '2026-03-15');
INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P3', 'L2', 620.00, DATE '2026-03-01');
INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P4', 'L4', 430.00, DATE '2026-04-05');
INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P5', 'L5', 1100.00, DATE '2025-12-10');
INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P6', 'L5', 1100.00, DATE '2026-01-10');
INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P7', 'L5', 1100.00, DATE '2026-02-10');
INSERT INTO tbl_loan_payments (payment_id, loan_id, amount, paid_date) VALUES ('P8', 'L2', 620.00, DATE '2026-04-01');

CREATE TABLE tbl_loan_status_history (
    history_id VARCHAR2(20) PRIMARY KEY,
    loan_id VARCHAR2(20) REFERENCES tbl_loans(loan_id),
    status VARCHAR2(20),
    changed_at TIMESTAMP DEFAULT SYSTIMESTAMP
);

INSERT INTO tbl_loan_status_history (history_id, loan_id, status, changed_at) VALUES ('H1', 'L1', 'ACTIVE', TIMESTAMP '2026-01-15 09:00:00');
INSERT INTO tbl_loan_status_history (history_id, loan_id, status, changed_at) VALUES ('H2', 'L3', 'PENDING', TIMESTAMP '2026-02-20 11:30:00');
INSERT INTO tbl_loan_status_history (history_id, loan_id, status, changed_at) VALUES ('H3', 'L5', 'ACTIVE', TIMESTAMP '2025-11-10 10:00:00');
INSERT INTO tbl_loan_status_history (history_id, loan_id, status, changed_at) VALUES ('H4', 'L5', 'CLOSED', TIMESTAMP '2026-02-10 16:45:00');
INSERT INTO tbl_loan_status_history (history_id, loan_id, status, changed_at) VALUES ('H5', 'L6', 'PENDING', TIMESTAMP '2026-03-18 14:20:00');

-- ── Module 2: Risk & Compliance ─────────────────────────────────────────
CREATE TABLE tbl_risk_tiers (
    tier_id NUMBER PRIMARY KEY,
    tier_name VARCHAR2(50),
    min_score NUMBER,
    max_score NUMBER,
    updated_at TIMESTAMP DEFAULT SYSTIMESTAMP
);

INSERT INTO tbl_risk_tiers (tier_id, tier_name, min_score, max_score) VALUES (1, 'Low Risk', 750, 850);
INSERT INTO tbl_risk_tiers (tier_id, tier_name, min_score, max_score) VALUES (2, 'Medium Risk', 650, 749);
INSERT INTO tbl_risk_tiers (tier_id, tier_name, min_score, max_score) VALUES (3, 'High Risk', 550, 649);
INSERT INTO tbl_risk_tiers (tier_id, tier_name, min_score, max_score) VALUES (4, 'Very High Risk', 300, 549);

CREATE TABLE tbl_credit_checks (
    check_id VARCHAR2(20) PRIMARY KEY,
    applicant_name VARCHAR2(100),
    credit_score NUMBER,
    tier_id NUMBER REFERENCES tbl_risk_tiers(tier_id),
    checked_date DATE
);

INSERT INTO tbl_credit_checks (check_id, applicant_name, credit_score, tier_id, checked_date) VALUES ('C1', 'Jane Doe', 780, 1, DATE '2026-01-14');
INSERT INTO tbl_credit_checks (check_id, applicant_name, credit_score, tier_id, checked_date) VALUES ('C2', 'Marcus Chen', 690, 2, DATE '2026-01-30');
INSERT INTO tbl_credit_checks (check_id, applicant_name, credit_score, tier_id, checked_date) VALUES ('C3', 'Amara Okafor', 610, 3, DATE '2026-02-19');
INSERT INTO tbl_credit_checks (check_id, applicant_name, credit_score, tier_id, checked_date) VALUES ('C4', 'Sofia Rossi', 805, 1, DATE '2026-03-04');
INSERT INTO tbl_credit_checks (check_id, applicant_name, credit_score, tier_id, checked_date) VALUES ('C5', 'Priya Nair', 671, 2, DATE '2026-03-17');

CREATE TABLE tbl_compliance_flags (
    flag_id VARCHAR2(20) PRIMARY KEY,
    check_id VARCHAR2(20) REFERENCES tbl_credit_checks(check_id),
    flag_type VARCHAR2(50),
    resolved NUMBER(1) DEFAULT 0
);

INSERT INTO tbl_compliance_flags (flag_id, check_id, flag_type, resolved) VALUES ('F1', 'C3', 'MANUAL_REVIEW', 0);
INSERT INTO tbl_compliance_flags (flag_id, check_id, flag_type, resolved) VALUES ('F2', 'C5', 'INCOME_VERIFICATION', 0);
INSERT INTO tbl_compliance_flags (flag_id, check_id, flag_type, resolved) VALUES ('F3', 'C2', 'ADDRESS_MISMATCH', 1);

-- ── Module 3: Pricing & Rates ────────────────────────────────────────────
CREATE TABLE tbl_param_rates (
    rate_code VARCHAR2(20) PRIMARY KEY,
    rate_name VARCHAR2(100),
    rate_value NUMBER(10,2),
    effective_date DATE,
    is_active NUMBER(1) DEFAULT 1
);

INSERT INTO tbl_param_rates (rate_code, rate_name, rate_value, effective_date, is_active) VALUES ('T1', 'Tier 1 Rate', 4.50, DATE '2026-01-01', 1);
INSERT INTO tbl_param_rates (rate_code, rate_name, rate_value, effective_date, is_active) VALUES ('T2', 'Tier 2 Rate', 5.25, DATE '2026-01-01', 1);
INSERT INTO tbl_param_rates (rate_code, rate_name, rate_value, effective_date, is_active) VALUES ('T3', 'Tier 3 Rate', 6.10, DATE '2026-01-01', 1);
INSERT INTO tbl_param_rates (rate_code, rate_name, rate_value, effective_date, is_active) VALUES ('T4', 'Tier 4 Rate', 6.85, DATE '2026-02-01', 1);
INSERT INTO tbl_param_rates (rate_code, rate_name, rate_value, effective_date, is_active) VALUES ('T5', 'Tier 5 Rate', 7.40, DATE '2026-02-01', 0);

CREATE TABLE tbl_fee_schedule (
    fee_id VARCHAR2(20) PRIMARY KEY,
    rate_code VARCHAR2(20) REFERENCES tbl_param_rates(rate_code),
    fee_name VARCHAR2(100),
    fee_amount NUMBER(10,2)
);

INSERT INTO tbl_fee_schedule (fee_id, rate_code, fee_name, fee_amount) VALUES ('FE1', 'T1', 'Origination Fee', 150.00);
INSERT INTO tbl_fee_schedule (fee_id, rate_code, fee_name, fee_amount) VALUES ('FE2', 'T2', 'Origination Fee', 175.00);
INSERT INTO tbl_fee_schedule (fee_id, rate_code, fee_name, fee_amount) VALUES ('FE3', 'T3', 'Origination Fee', 210.00);
INSERT INTO tbl_fee_schedule (fee_id, rate_code, fee_name, fee_amount) VALUES ('FE4', 'T1', 'Late Payment Fee', 35.00);

-- ── Standalone: no primary key, no foreign key ──────────────────────────
CREATE TABLE tbl_audit_log (
    log_time TIMESTAMP DEFAULT SYSTIMESTAMP,
    actor VARCHAR2(50),
    action VARCHAR2(100)
);

INSERT INTO tbl_audit_log (actor, action) VALUES ('system', 'nightly batch completed');
INSERT INTO tbl_audit_log (actor, action) VALUES ('jsmith', 'updated TBL_PARAM_RATES');
INSERT INTO tbl_audit_log (actor, action) VALUES ('system', 'compliance scan completed');

COMMIT;
