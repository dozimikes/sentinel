# Simple Push Script with Better Error Handling

Write-Host "=" * 60 -ForegroundColor Cyan
Write-Host "SENTINEL - GitHub Push Script" -ForegroundColor Cyan  
Write-Host "=" * 60 -ForegroundColor Cyan
Write-Host ""

# Check if repository exists on GitHub
Write-Host "Step 1: Checking if GitHub repository exists..." -ForegroundColor Yellow
Write-Host ""
Write-Host "Please verify in your browser:" -ForegroundColor White
Write-Host "  https://github.com/dozimikes/sentinel" -ForegroundColor Green
Write-Host ""
Write-Host "Does the repository exist on GitHub? (Y/N): " -NoNewline -ForegroundColor Cyan
$repoExists = Read-Host

if ($repoExists -ne "Y" -and $repoExists -ne "y") {
    Write-Host ""
    Write-Host "Please create the repository on GitHub first:" -ForegroundColor Red
    Write-Host "  1. Go to: https://github.com/new" -ForegroundColor White
    Write-Host "  2. Repository name: sentinel" -ForegroundColor White
    Write-Host "  3. Make it PUBLIC (important!)" -ForegroundColor White
    Write-Host "  4. Do NOT initialize with README" -ForegroundColor White
    Write-Host "  5. Click 'Create repository'" -ForegroundColor White
    Write-Host ""
    Write-Host "Then run this script again." -ForegroundColor Yellow
    exit 0
}

Write-Host ""
Write-Host "Step 2: Attempting to push commits..." -ForegroundColor Yellow
Write-Host "This will take several minutes for 1.57 GB of data..." -ForegroundColor White
Write-Host ""

# Try the push
$output = git push -f origin master 2>&1 | Out-String

# Check for success indicators
if ($output -match "Everything up-to-date" -or $output -match "master -> master") {
    Write-Host "SUCCESS! Push completed." -ForegroundColor Green
    Write-Host ""
    Write-Host "Verify your commits at:" -ForegroundColor Cyan
    Write-Host "  https://github.com/dozimikes/sentinel/commits/master" -ForegroundColor Green
} 
elseif ($output -match "fatal.*credentials" -or $output -match "Authentication failed") {
    Write-Host "AUTHENTICATION REQUIRED" -ForegroundColor Red
    Write-Host ""
    Write-Host "GitHub is asking for authentication. Try one of these:" -ForegroundColor Yellow
    Write-Host ""
    Write-Host "Option 1 - Use GitHub CLI (recommended):" -ForegroundColor White
    Write-Host "  gh auth login" -ForegroundColor Green
    Write-Host "  git push -f origin master" -ForegroundColor Green
    Write-Host ""
    Write-Host "Option 2 - Use Personal Access Token:" -ForegroundColor White
    Write-Host "  1. Create token at: https://github.com/settings/tokens" -ForegroundColor Green
    Write-Host "  2. When prompted, use token as password" -ForegroundColor Green
    Write-Host ""
}
elseif ($output -match "RPC failed" -or $output -match "Connection was reset") {
    Write-Host "CONNECTION RESET (but data may have been received)" -ForegroundColor Yellow
    Write-Host ""
    Write-Host "The push uploaded all data but timed out on acknowledgment." -ForegroundColor White
    Write-Host "This is common with large repositories." -ForegroundColor White
    Write-Host ""
    Write-Host "Check if your commits are on GitHub:" -ForegroundColor Cyan
    Write-Host "  https://github.com/dozimikes/sentinel/commits/master" -ForegroundColor Green
    Write-Host ""
    Write-Host "If you see 24 commits from 2022-2023, it worked!" -ForegroundColor Yellow
}
else {
    Write-Host "UNKNOWN RESULT" -ForegroundColor Yellow
    Write-Host ""
    Write-Host "Full output:" -ForegroundColor White
    Write-Host $output
    Write-Host ""
    Write-Host "Check the repository manually:" -ForegroundColor Cyan
    Write-Host "  https://github.com/dozimikes/sentinel" -ForegroundColor Green
}
