on run argv
	if (count of argv) < 5 then error "引数が不足しています"
	set sourcePID to item 1 of argv
	set shadowName to item 2 of argv
	set parentPID to item 3 of argv
	set insertionArgCount to (count of argv) - 3
	set insertionCount to insertionArgCount div 2
	if (insertionCount * 2) is not insertionArgCount then error "挿入位置と新IDは組で指定してください"
	tell application "Music"
		if (count of (every user playlist whose name is shadowName)) is not 0 then error "同名の復元検証プレイリストが既に存在します"
		set sourceMatches to every user playlist whose persistent ID is sourcePID
		if (count of sourceMatches) is not 1 then error "元プレイリストを一意に取得できません"
		set sourcePlaylist to item 1 of sourceMatches
		set sourceCount to count of tracks of sourcePlaylist
		set expectedFinalCount to sourceCount + insertionCount
		set shadowPlaylist to make new user playlist with properties {name:shadowName}
		if parentPID is not "" then
			set parentMatches to every playlist whose persistent ID is parentPID
			if (count of parentMatches) is not 1 then error "親フォルダを一意に取得できません"
			move shadowPlaylist to item 1 of parentMatches
		end if
		set sourceCursor to 1
		set originalCursor to 1
		set argIndex to 4
		repeat while argIndex <= (count of argv)
			set insertPosition to (item argIndex of argv) as integer
			set candidatePID to item (argIndex + 1) of argv
			if insertPosition < originalCursor or insertPosition > expectedFinalCount then error "挿入位置が昇順でないか範囲外です"
			set prefixCount to insertPosition - originalCursor
			if prefixCount > 0 then
				set prefixEnd to sourceCursor + prefixCount - 1
				if prefixEnd > sourceCount then error "元プレイリストのコピー範囲が不正です"
				duplicate (tracks sourceCursor thru prefixEnd of sourcePlaylist) to shadowPlaylist
				set sourceCursor to prefixEnd + 1
			end if
			set candidateMatches to every file track of library playlist 1 whose persistent ID is candidatePID
			if (count of candidateMatches) is not 1 then error "復元曲を一意に取得できません"
			duplicate (item 1 of candidateMatches) to shadowPlaylist
			set originalCursor to insertPosition + 1
			set argIndex to argIndex + 2
		end repeat
		if sourceCursor <= sourceCount then duplicate (tracks sourceCursor thru sourceCount of sourcePlaylist) to shadowPlaylist
		if (count of tracks of shadowPlaylist) is not expectedFinalCount then error "影プレイリストの曲数が一致しません"
		return (persistent ID of shadowPlaylist) & tab & ((count of tracks of shadowPlaylist) as text)
	end tell
end run
