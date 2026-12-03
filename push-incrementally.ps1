# Incremental Push Script - Push commits in batches to avoid timeouts

Write-Host "Pushing commits incrementally to avoid connection resets..." -ForegroundColor Cyan
Write-Host ""

# Get all commit hashes in reverse order (oldest first)
$commits = git rev-list --reverse master

$total = $commits.Count
Write-Host "Total commits to push: $total" -ForegroundColor Yellow
Write-Host ""

# Push in batches of 5 commits
$batchSize = 5
$pushed = 0

for ($i = 0; $i -lt $total; $i += $batchSize) {
    $endIndex = [Math]::Min($i + $batchSize - 1, $total - 1)
    $commitHash = $commits[$endIndex]
    
    $pushed = $endIndex + 1
    Write-Host "[$pushed/$total] Pushing up to commit: $commitHash" -ForegroundColor Green
    
    git push -f origin "${commitHash}:refs/heads/master" 2>&1 | Out-Null
    
    if ($LASTEXITCODE -eq 0) {
        Write-Host "  Success" -ForegroundColor Green
    } else {
        Write-Host "  Failed - retrying..." -ForegroundColor Yellow
        Start-Sleep -Seconds 5
        git push -f origin "${commitHash}:refs/heads/master" 2>&1 | Out-Null
        if ($LASTEXITCODE -ne 0) {
            Write-Host "  Failed again - stopping" -ForegroundColor Red
            exit 1
        }
    }
    
    Start-Sleep -Seconds 2
}

# Final push to ensure everything is up to date
Write-Host ""
Write-Host "Final push to sync..." -ForegroundColor Cyan
git push -f origin master

Write-Host ""
Write-Host "All commits pushed successfully!" -ForegroundColor Green
Write-Host ""
Write-Host "View your repository:" -ForegroundColor Cyan
Write-Host "  https://github.com/dozimikes/sentinel" -ForegroundColor Green
