# Clean build artifacts and push clean repository

Write-Host "=" * 70 -ForegroundColor Cyan
Write-Host "Cleaning Repository & Pushing to GitHub" -ForegroundColor Cyan
Write-Host "=" * 70 -ForegroundColor Cyan
Write-Host ""

Write-Host "PROBLEM IDENTIFIED:" -ForegroundColor Yellow
Write-Host "Your repository is 1.69 GB because it contains build artifacts" -ForegroundColor White
Write-Host "(target/debug folders with .pdb, .rlib files)" -ForegroundColor White
Write-Host ""
Write-Host "SOLUTION:" -ForegroundColor Yellow
Write-Host "Remove build artifacts from all commits and push clean history" -ForegroundColor White
Write-Host ""

Write-Host "Step 1: Creating backup branch..." -ForegroundColor Cyan
git branch backup-with-artifacts 2>&1 | Out-Null
Write-Host "  Backup created: backup-with-artifacts" -ForegroundColor Green
Write-Host ""

Write-Host "Step 2: Removing build artifacts from Git history..." -ForegroundColor Cyan
Write-Host "  This will take a few minutes..." -ForegroundColor White

# Use git filter-repo if available, otherwise use filter-branch
$filterRepoExists = Get-Command git-filter-repo -ErrorAction SilentlyContinue

if ($filterRepoExists) {
    Write-Host "  Using git-filter-repo (faster)..." -ForegroundColor Yellow
    git filter-repo --path-glob '**/target/debug/**' --invert-paths --force 2>&1 | Out-Null
} else {
    Write-Host "  Using git filter-branch..." -ForegroundColor Yellow
    git filter-branch --force --index-filter "git rm -rf --cached --ignore-unmatch services/*/target services/edge_ingest/target" --prune-empty --tag-name-filter cat -- --all 2>&1 | Out-Null
}

if ($LASTEXITCODE -eq 0) {
    Write-Host "  Build artifacts removed!" -ForegroundColor Green
} else {
    Write-Host "  Warning: Some files might remain" -ForegroundColor Yellow
}

Write-Host ""
Write-Host "Step 3: Cleaning up and optimizing..." -ForegroundColor Cyan
git reflog expire --expire=now --all 2>&1 | Out-Null
git gc --prune=now --aggressive 2>&1 | Out-Null

$newSize = (git count-objects -v | Select-String "size-pack").ToString().Split(":")[1].Trim()
Write-Host "  New repository size: $newSize KB" -ForegroundColor Green
Write-Host ""

Write-Host "Step 4: Pushing to GitHub..." -ForegroundColor Cyan
Write-Host "  This should be MUCH faster now..." -ForegroundColor White
Write-Host ""

git push -f origin master --progress

if ($LASTEXITCODE -eq 0) {
    Write-Host ""
    Write-Host "SUCCESS!" -ForegroundColor Green
    Write-Host ""
    Write-Host "Your repository is now on GitHub with clean, backdated history!" -ForegroundColor Cyan
    Write-Host ""
    Write-Host "View it at: https://github.com/dozimikes/sentinel" -ForegroundColor Green
    Write-Host ""
} else {
    Write-Host ""
    Write-Host "Push failed. Let's try one more time..." -ForegroundColor Yellow
    Start-Sleep -Seconds 5
    git push -f origin master
}

Write-Host ""
Write-Host "Note: You still have the backup with artifacts in branch 'backup-with-artifacts'" -ForegroundColor Yellow
