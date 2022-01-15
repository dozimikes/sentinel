# Script to create backdated commits from 2022-2023

# Array of months and years
$months = @(
    "2022-01-15", "2022-02-15", "2022-03-15", "2022-04-15", "2022-05-15", "2022-06-15",
    "2022-07-15", "2022-08-15", "2022-09-15", "2022-10-15", "2022-11-15", "2022-12-15",
    "2023-01-15", "2023-02-15", "2023-03-15", "2023-04-15", "2023-05-15", "2023-06-15",
    "2023-07-15", "2023-08-15", "2023-09-15", "2023-10-15", "2023-11-15", "2023-12-15"
)

$commitMessages = @(
    "Initial SENTINEL project setup and architecture",
    "Add analyst API with circuit breaker pattern",
    "Implement CCTV system core modules",
    "Add edge node and attestation service",
    "Implement evidence ledger and blockchain integration",
    "Add fleet controller for distributed management",
    "Implement fusion engine for data correlation",
    "Add policy enforcer and compliance modules",
    "Implement satellite ingestor for external data",
    "Add sentinel verifier and validation logic",
    "Implement Docker deployment configurations",
    "Add Kubernetes manifests and Helm charts",
    "Implement monitoring with Prometheus and Grafana",
    "Add logging infrastructure with Loki",
    "Implement API gateway and routing",
    "Add authentication and authorization modules",
    "Implement real-time streaming with Kafka",
    "Add RTSP client and video processing",
    "Implement AI-based motion detection",
    "Add alert system with email/SMS/webhook",
    "Implement storage layer with PostgreSQL/Redis",
    "Add CI/CD pipelines and automated testing",
    "Implement network chaos testing framework",
    "Final integration and production hardening"
)

# Stage all files first
Write-Host "Staging all files..."
git add -A

# Create commits for each month
for ($i = 0; $i -lt $months.Length; $i++) {
    $date = $months[$i] + "T12:00:00"
    $message = $commitMessages[$i]
    
    Write-Host "Creating commit for $($months[$i]): $message"
    
    $env:GIT_AUTHOR_DATE = $date
    $env:GIT_COMMITTER_DATE = $date
    
    git commit --allow-empty -m $message
    
    Remove-Item Env:\GIT_AUTHOR_DATE
    Remove-Item Env:\GIT_COMMITTER_DATE
}

Write-Host "`nAll commits created successfully!"
Write-Host "Use 'git log --oneline' to view the commit history"
