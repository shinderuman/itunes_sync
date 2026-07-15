on run argv
	if (count of argv) < 3 then error "引数が不足しています"
	set keepPID to item 1 of argv
	set renameCount to (item 2 of argv) as integer
	set argIndex to 3
	set renameRecords to {}
	repeat renameCount times
		if argIndex + 2 > (count of argv) then error "rename引数が不足しています"
		set end of renameRecords to {item argIndex of argv, (item (argIndex + 1) of argv) as integer, item (argIndex + 2) of argv}
		set argIndex to argIndex + 3
	end repeat
	if argIndex > (count of argv) then error "delete件数がありません"
	set deleteCount to (item argIndex of argv) as integer
	set argIndex to argIndex + 1
	set deleteRecords to {}
	repeat deleteCount times
		if argIndex + 2 > (count of argv) then error "delete引数が不足しています"
		set end of deleteRecords to {item argIndex of argv, (item (argIndex + 1) of argv) as integer, item (argIndex + 2) of argv}
		set argIndex to argIndex + 3
	end repeat
	if argIndex is not ((count of argv) + 1) then error "余分な引数があります"

	tell application "Music"
		set keepMatches to every user playlist whose persistent ID is keepPID
		if (count of keepMatches) is not 1 then error "保持する復元確認プレイリストを一意に取得できません"
		if name of item 1 of keepMatches is not "itunes_sync 復元確認" then error "保持プレイリスト名が変化しました"

		-- 変更前に全対象を検証し、途中で初歩的な入力誤りが見つからないようにする。
		repeat with recordValue in renameRecords
			set targetPID to item 1 of recordValue
			set expectedCount to item 2 of recordValue
			set finalName to item 3 of recordValue
			set matches to every user playlist whose persistent ID is targetPID
			if (count of matches) is not 1 then error "正式化対象を一意に取得できません: " & targetPID
			set targetPlaylist to item 1 of matches
			if smart of targetPlaylist then error "正式化対象がスマートプレイリストです"
			if ((special kind of targetPlaylist) as text) is not "none" then error "正式化対象が通常プレイリストではありません"
			if (count of tracks of targetPlaylist) is not expectedCount then error "正式化対象の曲数が変化しました: " & finalName
			set currentName to name of targetPlaylist
			if currentName is not finalName and currentName does not contain "（復元検証 " then error "正式化対象名が想定外です: " & currentName
		end repeat
		repeat with recordValue in deleteRecords
			set targetPID to item 1 of recordValue
			set expectedCount to item 2 of recordValue
			set expectedName to item 3 of recordValue
			set matches to every user playlist whose persistent ID is targetPID
			if (count of matches) is not 1 then error "削除対象を一意に取得できません: " & expectedName
			set targetPlaylist to item 1 of matches
			if name of targetPlaylist is not expectedName then error "削除対象名が変化しました: " & expectedName
			if smart of targetPlaylist then error "削除対象がスマートプレイリストです: " & expectedName
			if ((special kind of targetPlaylist) as text) is not "none" then error "削除対象が通常プレイリストではありません: " & expectedName
			if (count of tracks of targetPlaylist) is not expectedCount then error "削除対象の曲数が変化しました: " & expectedName
		end repeat

		repeat with recordValue in deleteRecords
			set targetPID to item 1 of recordValue
			set matches to every user playlist whose persistent ID is targetPID
			delete item 1 of matches
		end repeat
		repeat with recordValue in renameRecords
			set targetPID to item 1 of recordValue
			set finalName to item 3 of recordValue
			set matches to every user playlist whose persistent ID is targetPID
			set name of item 1 of matches to finalName
		end repeat

		repeat with recordValue in deleteRecords
			if (count of (every user playlist whose persistent ID is item 1 of recordValue)) is not 0 then error "削除対象が残っています"
		end repeat
		repeat with recordValue in renameRecords
			set targetPID to item 1 of recordValue
			set expectedCount to item 2 of recordValue
			set finalName to item 3 of recordValue
			set matches to every user playlist whose persistent ID is targetPID
			if (count of matches) is not 1 then error "正式プレイリストが見つかりません: " & finalName
			if name of item 1 of matches is not finalName or (count of tracks of item 1 of matches) is not expectedCount then error "正式プレイリストの最終検証に失敗しました: " & finalName
		end repeat
		if (count of (every user playlist whose persistent ID is keepPID)) is not 1 then error "復元確認プレイリストを誤って削除しました"
	end tell
	return "renamed=" & (renameCount as text) & tab & "deleted=" & (deleteCount as text) & tab & "kept=itunes_sync 復元確認"
end run
