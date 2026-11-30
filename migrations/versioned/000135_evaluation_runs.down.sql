DROP INDEX IF EXISTS idx_evaluation_case_results_tenant;
DROP INDEX IF EXISTS idx_evaluation_case_results_run;
DROP TABLE IF EXISTS evaluation_case_results;

DROP INDEX IF EXISTS idx_evaluation_runs_tenant_status;
DROP INDEX IF EXISTS idx_evaluation_runs_tenant_dataset;
DROP TABLE IF EXISTS evaluation_runs;
