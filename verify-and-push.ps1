# Script to verify repository status and push commits

Write-Host "=" * 60
Write-Host "SENTINEL Repository Push Verification" -ForegroundColor Cyan
Write-Host "=" * 60
Write-Host ""

# Show local commits count
Write-Host "Local commits:" -ForegroundColor Yellow
$localCount = (git log --oneline --first-parent master 2>$null | Measure-Object).Count
Write-Host "  Total: $localCount commits" -ForegroundColor Green
Write-Host ""

# Show the date range of commits
Write-Host "Commit date range:" -ForegroundColor Yellow
$oldestDate = git log --first-parent master --format="%ai" --reverse | Select-Object -First 1
$newestDate = git log --first-parent master --format="%ai" | Select-Object -First 1  
Write-Host "  Oldest: $oldestDate" -ForegroundColor Green
Write-Host "  Newest: $newestDate" -ForegroundColor Green
Write-Host ""

# Show first 5 and last 5 commits
Write-Host "Recent commits:" -ForegroundColor Yellow
git log --oneline --first-parent master | Select-Object -First 5
Write-Host ""

Write-Host "Oldest commits:" -ForegroundColor Yellow
git log --oneline --first-parent master --reverse | Select-Object -First 5
Write-Host ""

# Attempt to fetch from remote
Write-Host "Checking remote repository..." -ForegroundColor Yellow
git fetch origin 2>&1 | Out-Null
if ($LASTEXITCODE -eq 0) {
    Write-Host "  Successfully connected to remote" -ForegroundColor Green
    
    # Check if remote has master branch
    $remoteMaster = git rev-parse origin/master 2>$null
    if ($remoteMaster) {
        $remoteCount = (git log --oneline origin/master 2>$null | Measure-Object).Count
        Write-Host "  Remote has $remoteCount commits" -ForegroundColor Green
    } else {
        Write-Host "  Remote master branch not found" -ForegroundColor Red
    }
} else {
    Write-Host "  Could not connect to remote" -ForegroundColor Red
}
Write-Host ""

# Offer to push
Write-Host "=" * 60
Write-Host "Ready to push? (Y/N): " -NoNewline -ForegroundColor Cyan
$answer = Read-Host

if ($answer -eq "Y" -or $answer -eq "y") {
    Write-Host ""
    Write-Host "Pushing to GitHub..." -ForegroundColor Yellow
    Write-Host "This may take several minutes for the large repository..."
    Write-Host ""
    
    git push -f origin master --progress
    
    if ($LASTEXITCODE -eq 0) {
        Write-Host ""
        Write-Host "Push completed successfully!" -ForegroundColor Green
    } else {
        Write-Host ""
        Write-Host "Push encountered issues. Check output above." -ForegroundColor Red
    }
} else {
    Write-Host "Push cancelled." -ForegroundColor Yellow
}

Write-Host ""
Write-Host "To view your repository:" -ForegroundColor Cyan
Write-Host "  https://github.com/dozimikes/sentinel" -ForegroundColor Green
