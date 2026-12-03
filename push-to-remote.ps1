# Script to push the backdated commits to a remote repository
# 
# Usage: 
#   .\push-to-remote.ps1 <remote-url>
#
# Example:
#   .\push-to-remote.ps1 https://github.com/username/sentinel.git
#   .\push-to-remote.ps1 git@github.com:username/sentinel.git

param(
    [Parameter(Mandatory=$true)]
    [string]$RemoteUrl
)

Write-Host "Adding remote origin..."
git remote add origin $RemoteUrl

Write-Host "`nPushing to remote (this may take a while)..."
git push -u origin master --force

Write-Host "`nPush complete! Your backdated commits are now on the remote repository."
Write-Host "View them at your repository's commits page."
