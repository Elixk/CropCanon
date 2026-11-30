DO $$ BEGIN RAISE NOTICE '[Migration 000135] Creating evaluation_runs and evaluation_case_results tables...'; END $$;

CREATE TABLE IF NOT EXISTS evaluation_runs (
    id VARCHAR(128) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    dataset_id VARCHAR(128) NOT NULL DEFAULT '',
    dataset_format VARCHAR(64) NOT NULL DEFAULT '',
    knowledge_base_id VARCHAR(64) NOT NULL DEFAULT '',
    version_tag VARCHAR(128) NOT NULL DEFAULT '',
    status INTEGER NOT NULL DEFAULT 0,
    err_msg TEXT NOT NULL DEFAULT '',
    total INTEGER NOT NULL DEFAULT 0,
    finished INTEGER NOT NULL DEFAULT 0,
    config_snapshot TEXT NOT NULL DEFAULT '{}',
    metric_snapshot TEXT NOT NULL DEFAULT '{}',
    citation_verification_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    numeric_accuracy DOUBLE PRECISION NOT NULL DEFAULT 0,
    unanswerable_abstention_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    false_abstention_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    cross_crop_contamination_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    latency_p50_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
    latency_p95_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
    start_time TIMESTAMPTZ NOT NULL,
    end_time TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_evaluation_runs_tenant_dataset
    ON evaluation_runs(tenant_id, dataset_id, created_at);
CREATE INDEX IF NOT EXISTS idx_evaluation_runs_tenant_status
    ON evaluation_runs(tenant_id, status);

CREATE TABLE IF NOT EXISTS evaluation_case_results (
    id VARCHAR(128) PRIMARY KEY,
    run_id VARCHAR(128) NOT NULL,
    tenant_id BIGINT NOT NULL,
    case_index INTEGER NOT NULL DEFAULT 0,
    case_id VARCHAR(128) NOT NULL DEFAULT '',
    crop_domain VARCHAR(64) NOT NULL DEFAULT '',
    question TEXT NOT NULL DEFAULT '',
    expected_answer TEXT NOT NULL DEFAULT '',
    generated_answer TEXT NOT NULL DEFAULT '',
    unanswerable BOOLEAN NOT NULL DEFAULT FALSE,
    abstained BOOLEAN NOT NULL DEFAULT FALSE,
    verification_status VARCHAR(32) NOT NULL DEFAULT '',
    citation_verified BOOLEAN NOT NULL DEFAULT FALSE,
    numeric_accurate BOOLEAN NOT NULL DEFAULT FALSE,
    cross_crop_contaminated BOOLEAN NOT NULL DEFAULT FALSE,
    latency_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
    pipeline_trace TEXT NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_evaluation_case_results_run
    ON evaluation_case_results(run_id, case_index);
CREATE INDEX IF NOT EXISTS idx_evaluation_case_results_tenant
    ON evaluation_case_results(tenant_id, run_id);
