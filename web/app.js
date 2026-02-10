const displayNameInput = document.getElementById("displayNameInput");
const meetingCodeInput = document.getElementById("meetingCodeInput");
const createMeetingBtn = document.getElementById("createMeetingBtn");
const joinMeetingBtn = document.getElementById("joinMeetingBtn");
const lobbyPanel = document.getElementById("lobbyPanel");
const meetingPanel = document.getElementById("meetingPanel");
const activeMeetingCode = document.getElementById("activeMeetingCode");
const shareLink = document.getElementById("shareLink");
const copyLinkBtn = document.getElementById("copyLinkBtn");
const connectionState = document.getElementById("connectionState");
const localVideo = document.getElementById("localVideo");
const remoteGrid = document.getElementById("remoteGrid");
const muteToggleBtn = document.getElementById("muteToggleBtn");
const cameraToggleBtn = document.getElementById("cameraToggleBtn");
const leaveBtn = document.getElementById("leaveBtn");
const participantsList = document.getElementById("participantsList");
const notice = document.getElementById("notice");
const remoteVideoTemplate = document.getElementById("remoteVideoTemplate");

const state = {
  ws: null,
  meetingId: "",
  selfId: "",
  displayName: "",
  localStream: null,
  peerConnections: new Map(),
  participantNames: new Map(),
  remoteTiles: new Map(),
  pendingCandidates: new Map(),
  leaving: false,
  micEnabled: true,
  cameraEnabled: true,
};

createMeetingBtn.addEventListener("click", () => {
  void createMeeting();
});

joinMeetingBtn.addEventListener("click", () => {
  void joinMeeting();
});

copyLinkBtn.addEventListener("click", async () => {
  if (!shareLink.href || shareLink.href === "#") {
    return;
  }

  try {
    await navigator.clipboard.writeText(shareLink.href);
    setNotice("Invite link copied to clipboard.");
  } catch {
    setNotice("Clipboard access failed. Copy the link manually.", true);
  }
});

muteToggleBtn.addEventListener("click", () => {
  if (!state.localStream) {
    return;
  }

  state.micEnabled = !state.micEnabled;
  for (const track of state.localStream.getAudioTracks()) {
    track.enabled = state.micEnabled;
  }

  muteToggleBtn.textContent = state.micEnabled ? "Mute mic" : "Unmute mic";
});

cameraToggleBtn.addEventListener("click", () => {
  if (!state.localStream) {
    return;
  }

  state.cameraEnabled = !state.cameraEnabled;
  for (const track of state.localStream.getVideoTracks()) {
    track.enabled = state.cameraEnabled;
  }

  cameraToggleBtn.textContent = state.cameraEnabled ? "Turn camera off" : "Turn camera on";
});

leaveBtn.addEventListener("click", () => {
  leaveMeeting(false);
});

window.addEventListener("beforeunload", () => {
  leaveMeeting(true);
});

bootstrapFromURL();

async function createMeeting() {
  const displayName = normalizeDisplayName(displayNameInput.value);

  createMeetingBtn.disabled = true;
  setNotice("Creating meeting...");

  try {
    const response = await fetch("/api/v1/meetings", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ name: displayName }),
    });

    const payload = await response.json();
    if (!response.ok) {
      throw new Error(payload.error || "Unable to create meeting");
    }

    meetingCodeInput.value = payload.meetingId;
    await startMeeting(payload.meetingId, displayName);
  } catch (error) {
    setNotice(error.message || "Unable to create meeting.", true);
  } finally {
    createMeetingBtn.disabled = false;
  }
}

async function joinMeeting() {
  const meetingId = normalizeMeetingID(meetingCodeInput.value);
  const displayName = normalizeDisplayName(displayNameInput.value);

  if (!meetingId) {
    setNotice("Enter a meeting code to join.", true);
    return;
  }

  joinMeetingBtn.disabled = true;
  setNotice("Checking meeting...");

  try {
    const response = await fetch(`/api/v1/meetings/${encodeURIComponent(meetingId)}`);
    if (!response.ok) {
      const payload = await response.json().catch(() => ({}));
      throw new Error(payload.error || "Meeting does not exist");
    }

    await startMeeting(meetingId, displayName);
  } catch (error) {
    setNotice(error.message || "Unable to join meeting.", true);
  } finally {
    joinMeetingBtn.disabled = false;
  }
}

async function startMeeting(meetingId, displayName) {
  state.meetingId = meetingId;
  state.displayName = displayName;
  state.leaving = false;

  await ensureLocalMedia();

  lobbyPanel.classList.add("hidden");
  meetingPanel.classList.remove("hidden");

  const inviteURL = new URL(window.location.href);
  inviteURL.searchParams.set("meeting", meetingId);
  inviteURL.searchParams.set("name", displayName);

  activeMeetingCode.textContent = meetingId;
  shareLink.href = inviteURL.toString();
  shareLink.textContent = inviteURL.toString();

  window.history.replaceState({}, "", `/?meeting=${encodeURIComponent(meetingId)}&name=${encodeURIComponent(displayName)}`);

  connectWebSocket();
}

async function ensureLocalMedia() {
  if (state.localStream) {
    localVideo.srcObject = state.localStream;
    return;
  }

  try {
    state.localStream = await navigator.mediaDevices.getUserMedia({
      audio: true,
      video: {
        width: { ideal: 1280 },
        height: { ideal: 720 },
      },
    });

    localVideo.srcObject = state.localStream;
  } catch (error) {
    throw new Error("Camera/microphone access is required to join.");
  }
}

function connectWebSocket() {
  const scheme = window.location.protocol === "https:" ? "wss" : "ws";
  const url = `${scheme}://${window.location.host}/api/v1/ws?meetingId=${encodeURIComponent(state.meetingId)}&name=${encodeURIComponent(state.displayName)}`;

  state.ws = new WebSocket(url);

  state.ws.addEventListener("open", () => {
    setConnectionState("connected");
    setNotice("Connected. Waiting for participants...");
  });

  state.ws.addEventListener("message", (event) => {
    void handleServerMessage(event.data);
  });

  state.ws.addEventListener("close", () => {
    setConnectionState("disconnected");
    if (!state.leaving) {
      setNotice("Connection closed. Leave and re-join to reconnect.", true);
    }
  });

  state.ws.addEventListener("error", () => {
    setConnectionState("error");
    setNotice("WebSocket error. Check backend logs.", true);
  });
}

async function handleServerMessage(raw) {
  let envelope;
  try {
    envelope = JSON.parse(raw);
  } catch {
    setNotice("Received invalid message from server.", true);
    return;
  }

  const payload = envelope.payload || {};

  switch (envelope.type) {
    case "welcome":
      await handleWelcome(payload);
      break;
    case "peer-joined":
      handlePeerJoined(payload);
      break;
    case "peer-left":
      handlePeerLeft(payload);
      break;
    case "signal":
      await handleSignal(payload);
      break;
    case "error":
      setNotice(payload.message || "Server reported an error.", true);
      break;
    case "pong":
      break;
    default:
      setNotice(`Unhandled server message type: ${envelope.type}`, true);
      break;
  }
}

async function handleWelcome(payload) {
  state.selfId = payload.selfId;
  state.participantNames.set(state.selfId, state.displayName);

  const peers = Array.isArray(payload.peers) ? payload.peers : [];
  for (const peer of peers) {
    state.participantNames.set(peer.peerId, peer.name || fallbackPeerName(peer.peerId));
  }
  renderParticipants();

  for (const peer of peers) {
    await createPeerConnection(peer.peerId, true);
  }

  if (peers.length === 0) {
    setNotice("You are the first participant in this room.");
  } else {
    setNotice(`Connected with ${peers.length} participant(s).`);
  }
}

function handlePeerJoined(payload) {
  if (!payload.peerId || payload.peerId === state.selfId) {
    return;
  }

  state.participantNames.set(payload.peerId, payload.name || fallbackPeerName(payload.peerId));
  renderParticipants();
  setNotice(`${state.participantNames.get(payload.peerId)} joined.`);
}

function handlePeerLeft(payload) {
  if (!payload.peerId) {
    return;
  }

  const name = state.participantNames.get(payload.peerId) || fallbackPeerName(payload.peerId);
  cleanupPeer(payload.peerId);
  state.participantNames.delete(payload.peerId);
  renderParticipants();
  setNotice(`${name} left.`);
}

async function handleSignal(payload) {
  const fromPeerID = payload.from;
  if (!fromPeerID || !payload.data) {
    return;
  }

  if (!state.participantNames.has(fromPeerID)) {
    state.participantNames.set(fromPeerID, fallbackPeerName(fromPeerID));
    renderParticipants();
  }

  const pc = await createPeerConnection(fromPeerID, false);
  const signal = payload.data;

  if (signal.description) {
    const description = new RTCSessionDescription(signal.description);
    await pc.setRemoteDescription(description);

    if (description.type === "offer") {
      const answer = await pc.createAnswer();
      await pc.setLocalDescription(answer);
      sendSignal(fromPeerID, { description: pc.localDescription });
    }

    await flushPendingCandidates(fromPeerID, pc);
  }

  if (signal.candidate) {
    if (!pc.remoteDescription) {
      queuePendingCandidate(fromPeerID, signal.candidate);
      return;
    }

    try {
      await pc.addIceCandidate(new RTCIceCandidate(signal.candidate));
    } catch {
      setNotice("A network candidate could not be applied.", true);
    }
  }
}

async function createPeerConnection(peerId, shouldCreateOffer) {
  const existing = state.peerConnections.get(peerId);
  if (existing) {
    return existing;
  }

  const connection = new RTCPeerConnection({
    iceServers: [
      {
        urls: ["stun:stun.l.google.com:19302"],
      },
    ],
  });

  state.peerConnections.set(peerId, connection);

  for (const track of state.localStream.getTracks()) {
    connection.addTrack(track, state.localStream);
  }

  connection.addEventListener("icecandidate", (event) => {
    if (!event.candidate) {
      return;
    }

    sendSignal(peerId, { candidate: event.candidate });
  });

  connection.addEventListener("track", (event) => {
    const [stream] = event.streams;
    if (!stream) {
      return;
    }

    attachRemoteStream(peerId, stream);
  });

  connection.addEventListener("connectionstatechange", () => {
    if (connection.connectionState === "failed" || connection.connectionState === "closed") {
      cleanupPeer(peerId);
      renderParticipants();
    }
  });

  if (shouldCreateOffer) {
    const offer = await connection.createOffer();
    await connection.setLocalDescription(offer);
    sendSignal(peerId, { description: connection.localDescription });
  }

  return connection;
}

function sendSignal(target, data) {
  if (!state.ws || state.ws.readyState !== WebSocket.OPEN) {
    return;
  }

  state.ws.send(
    JSON.stringify({
      type: "signal",
      payload: {
        target,
        data,
      },
    }),
  );
}

function attachRemoteStream(peerId, stream) {
  let tile = state.remoteTiles.get(peerId);
  if (!tile) {
    const fragment = remoteVideoTemplate.content.cloneNode(true);
    tile = fragment.querySelector(".video-tile");
    tile.dataset.peerId = peerId;
    state.remoteTiles.set(peerId, tile);
    remoteGrid.appendChild(fragment);
  }

  const resolvedTile = state.remoteTiles.get(peerId);
  if (!resolvedTile) {
    return;
  }

  const video = resolvedTile.querySelector("video");
  const title = resolvedTile.querySelector(".display-name");

  video.srcObject = stream;
  title.textContent = state.participantNames.get(peerId) || fallbackPeerName(peerId);
}

function cleanupPeer(peerId) {
  const connection = state.peerConnections.get(peerId);
  if (connection) {
    connection.close();
    state.peerConnections.delete(peerId);
  }

  const tile = state.remoteTiles.get(peerId);
  if (tile) {
    tile.remove();
    state.remoteTiles.delete(peerId);
  }

  state.pendingCandidates.delete(peerId);
}

function leaveMeeting(isSilent) {
  if (state.leaving) {
    return;
  }

  state.leaving = true;

  if (state.ws && state.ws.readyState === WebSocket.OPEN) {
    state.ws.send(JSON.stringify({ type: "leave" }));
  }

  if (state.ws) {
    state.ws.close();
    state.ws = null;
  }

  for (const peerId of state.peerConnections.keys()) {
    cleanupPeer(peerId);
  }

  state.participantNames.clear();
  state.selfId = "";

  if (state.localStream) {
    for (const track of state.localStream.getTracks()) {
      track.stop();
    }
    state.localStream = null;
  }

  localVideo.srcObject = null;
  remoteGrid.innerHTML = "";
  participantsList.innerHTML = "";

  lobbyPanel.classList.remove("hidden");
  meetingPanel.classList.add("hidden");
  setConnectionState("disconnected");
  window.history.replaceState({}, "", "/");

  if (!isSilent) {
    setNotice("You left the meeting.");
  }
}

function renderParticipants() {
  participantsList.innerHTML = "";

  const entries = Array.from(state.participantNames.entries())
    .map(([peerId, name]) => ({ peerId, name }))
    .sort((a, b) => a.name.localeCompare(b.name));

  for (const entry of entries) {
    const item = document.createElement("li");
    if (entry.peerId === state.selfId) {
      item.textContent = `${entry.name} (you)`;
    } else {
      item.textContent = entry.name;
    }
    participantsList.appendChild(item);
  }
}

function setConnectionState(text) {
  connectionState.textContent = text;
  connectionState.dataset.state = text;
}

function setNotice(message, isError = false) {
  notice.textContent = message;
  notice.dataset.variant = isError ? "error" : "info";
}

function normalizeDisplayName(raw) {
  const value = raw.trim();
  if (!value) {
    return `Guest-${Math.random().toString(36).slice(2, 6).toUpperCase()}`;
  }
  return value.slice(0, 48);
}

function normalizeMeetingID(raw) {
  return raw.trim().toUpperCase();
}

function fallbackPeerName(peerId) {
  return `Peer-${peerId.slice(0, 4).toUpperCase()}`;
}

function queuePendingCandidate(peerId, candidate) {
  const queue = state.pendingCandidates.get(peerId) || [];
  queue.push(candidate);
  state.pendingCandidates.set(peerId, queue);
}

async function flushPendingCandidates(peerId, pc) {
  const queue = state.pendingCandidates.get(peerId);
  if (!queue || queue.length === 0) {
    return;
  }

  for (const candidate of queue) {
    try {
      await pc.addIceCandidate(new RTCIceCandidate(candidate));
    } catch {
      setNotice("A queued network candidate could not be applied.", true);
    }
  }

  state.pendingCandidates.delete(peerId);
}

function bootstrapFromURL() {
  const params = new URLSearchParams(window.location.search);
  const meeting = params.get("meeting");
  const name = params.get("name");

  if (name) {
    displayNameInput.value = name;
  }

  if (!meeting) {
    return;
  }

  meetingCodeInput.value = meeting;
  void joinMeeting();
}
