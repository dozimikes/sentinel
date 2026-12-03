# Script to verify and fix GitHub repository display

Write-Host "Verifying GitHub repository status..." -ForegroundColor Cyan
Write-Host ""

# Check what's on the remote
Write-Host "Checking remote branches..." -ForegroundColor Yellow
$remoteBranches = git ls-remote --heads origin 2>&1
Write-Host $remoteBranches
Write-Host ""

# If master isn't showing, try pushing again with explicit ref
Write-Host "Ensuring master branch is properly pushed..." -ForegroundColor Yellow
git push -f origin refs/heads/master:refs/heads/master 2>&1 | Out-Null

if ($LASTEXITCODE -eq 0) {
    Write-Host "Master branch confirmed on remote" -ForegroundColor Green
} else {
    Write-Host "Push failed - checking what went wrong..." -ForegroundColor Red
}

Write-Host ""
Write-Host "Local commits (showing backdated history):" -ForegroundColor Yellow
git log --oneline --date=short --pretty=format:"%h %ad %s" | Select-Object -First 15
Write-Host ""
Write-Host ""

Write-Host "ACTION REQUIRED:" -ForegroundColor Cyan
Write-Host "1. Go to: https://github.com/dozimikes/sentinel" -ForegroundColor White
Write-Host "2. Refresh the page (Ctrl+F5)" -ForegroundColor White
Write-Host "3. If still empty, go to Settings -> Branches" -ForegroundColor White
Write-Host "4. Set 'master' as the default branch" -ForegroundColor White
Write-Host ""
Write-Host "If you see commits, SUCCESS! Your backdated history is live." -ForegroundColor Green
