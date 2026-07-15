function run(argv) {
  if (argv.length === 0 || argv.length % 4 !== 0) {
    throw new Error("playlist name, persistent ID, position, expected track IDを組で指定してください");
  }
  const music = Application("Music");
  music.includeStandardAdditions = true;
  const initialState = String(music.playerState());
  if (initialState !== "stopped") {
    throw new Error("ユーザーの再生状態を変更しないため、Musicが停止中のときだけ検証します: " + initialState);
  }
  const initialVolume = music.soundVolume();
  const results = [];
  try {
    music.soundVolume = 0;
    for (let i = 0; i < argv.length; i += 4) {
      const playlistName = argv[i];
      const playlistPID = argv[i + 1];
      const position = Number(argv[i + 2]);
      const expectedPID = argv[i + 3];
      const playlists = music.userPlaylists.whose({persistentID: playlistPID})();
      if (playlists.length !== 1) throw new Error("プレイリストを一意に取得できません: " + playlistName);
      const playlist = playlists[0];
      const tracks = playlist.tracks();
      if (!Number.isInteger(position) || position < 1 || position > tracks.length) {
        throw new Error("再生位置が範囲外です: " + playlistName + " position=" + position);
      }
      const candidate = tracks[position - 1];
      const candidatePID = candidate.persistentID();
      if (candidatePID !== expectedPID) {
        throw new Error("指定位置の曲IDが計画と一致しません: " + playlistName + " expected=" + expectedPID + " actual=" + candidatePID);
      }
      music.play(candidate);
      delay(1.2);
      const state = String(music.playerState());
      const current = music.currentTrack();
      const currentPID = current ? current.persistentID() : "";
      const playerPosition = music.playerPosition();
      if (state !== "playing" || currentPID !== expectedPID || !(playerPosition > 0)) {
        throw new Error("Music再生確認に失敗しました: " + playlistName + " state=" + state + " current=" + currentPID + " position=" + playerPosition);
      }
      results.push({
        playlist_name: playlistName,
        playlist_persistent_id: playlistPID,
        playlist_position: position,
        track_persistent_id: expectedPID,
        player_state: state,
        player_position: playerPosition
      });
      music.stop();
    }
    return JSON.stringify({verified: true, muted_during_test: true, tests: results});
  } finally {
    try { music.stop(); } catch (_) {}
    try { music.soundVolume = initialVolume; } catch (_) {}
  }
}
