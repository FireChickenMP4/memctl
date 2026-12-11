const DEFAULT_PREFIX = "[MEM]";
const DOC_MIME = "application/vnd.google-apps.document";

function doPost(e) {
  try {
    if (!e || !e.postData || !e.postData.contents) {
      return jsonResponse({ ok: false, error: "empty_request_body" });
    }

    const props = PropertiesService.getScriptProperties();
    const expectedToken = props.getProperty("MEMCTL_TOKEN");
    if (!expectedToken) {
      return jsonResponse({ ok: false, error: "server_token_not_configured" });
    }

    const allowedPrefix = (props.getProperty("MEMCTL_PREFIX") || DEFAULT_PREFIX).trim() || DEFAULT_PREFIX;
    const req = JSON.parse(e.postData.contents);
    if (!req || typeof req.token !== "string" || !safeEqual(req.token, expectedToken)) {
      return jsonResponse({ ok: false, error: "unauthorized" });
    }

    switch (req.action) {
      case "ls":
        return jsonResponse({ ok: true, files: listMemoryDocs(allowedPrefix) });
      case "pull":
        return jsonResponse(pullDoc(req.title, allowedPrefix));
      case "push":
        return jsonResponse(pushDoc(req.title, req.content, allowedPrefix));
      default:
        return jsonResponse({ ok: false, error: "unknown_action" });
    }
  } catch (err) {
    return jsonResponse({
      ok: false,
      error: "internal_error",
      detail: err && err.message ? String(err.message) : String(err),
    });
  }
}

function listMemoryDocs(allowedPrefix) {
  const q = "name contains '" + escapeQuery(allowedPrefix) +
    "' and mimeType = '" + DOC_MIME + "' and trashed = false";
  const url = "https://www.googleapis.com/drive/v3/files?q=" +
    encodeURIComponent(q) +
    "&fields=files(id,name,modifiedTime)&orderBy=name&pageSize=50";

  const data = driveFetchJson("get", url);
  const files = (data.files || []).filter(function (f) {
    return typeof f.name === "string" && f.name.indexOf(allowedPrefix) === 0;
  });
  return files.map(function (f) {
    return { id: f.id, name: f.name, modifiedTime: f.modifiedTime || "" };
  });
}

function findDocByTitle(title, allowedPrefix) {
  if (typeof title !== "string" || title.indexOf(allowedPrefix) !== 0) {
    throw new Error("forbidden_title_prefix");
  }
  const q = "name = '" + escapeQuery(title) +
    "' and mimeType = '" + DOC_MIME + "' and trashed = false";
  const url = "https://www.googleapis.com/drive/v3/files?q=" +
    encodeURIComponent(q) +
    "&fields=files(id,name,modifiedTime)&pageSize=5";

  const data = driveFetchJson("get", url);
  const files = data.files || [];
  if (files.length === 0) {
    throw new Error("doc_not_found: " + title);
  }
  if (files.length > 1) {
    throw new Error("ambiguous_doc_title: " + title);
  }
  return files[0];
}

function pullDoc(title, allowedPrefix) {
  const file = findDocByTitle(title, allowedPrefix);
  const url = "https://www.googleapis.com/drive/v3/files/" +
    encodeURIComponent(file.id) +
    "/export?mimeType=" + encodeURIComponent("text/markdown");

  const res = UrlFetchApp.fetch(url, {
    method: "get",
    headers: { Authorization: "Bearer " + ScriptApp.getOAuthToken() },
    muteHttpExceptions: true,
  });
  const code = res.getResponseCode();
  if (code < 200 || code >= 300) {
    throw new Error("drive_export_failed_" + code + ": " + res.getContentText("UTF-8"));
  }
  return {
    ok: true,
    file: { id: file.id, name: file.name, modifiedTime: file.modifiedTime || "" },
    content: res.getContentText("UTF-8"),
  };
}

function pushDoc(title, content, allowedPrefix) {
  if (typeof content !== "string") {
    throw new Error("invalid_content");
  }
  const file = findDocByTitle(title, allowedPrefix);
  const url = "https://www.googleapis.com/upload/drive/v3/files/" +
    encodeURIComponent(file.id) +
    "?uploadType=media&fields=id,name,modifiedTime";

  const res = UrlFetchApp.fetch(url, {
    method: "patch",
    contentType: "text/markdown; charset=utf-8",
    payload: Utilities.newBlob(content, "text/markdown; charset=utf-8").getBytes(),
    headers: { Authorization: "Bearer " + ScriptApp.getOAuthToken() },
    muteHttpExceptions: true,
  });
  const code = res.getResponseCode();
  if (code < 200 || code >= 300) {
    throw new Error("drive_update_failed_" + code + ": " + res.getContentText("UTF-8"));
  }
  const updated = JSON.parse(res.getContentText("UTF-8"));
  return {
    ok: true,
    file: {
      id: updated.id || file.id,
      name: updated.name || file.name,
      modifiedTime: updated.modifiedTime || "",
    },
  };
}

function driveFetchJson(method, url) {
  const res = UrlFetchApp.fetch(url, {
    method: method,
    headers: { Authorization: "Bearer " + ScriptApp.getOAuthToken() },
    muteHttpExceptions: true,
  });
  const code = res.getResponseCode();
  const text = res.getContentText("UTF-8");
  if (code < 200 || code >= 300) {
    throw new Error("drive_api_failed_" + code + ": " + text);
  }
  return JSON.parse(text);
}

function escapeQuery(str) {
  return str.replace(/\\/g, "\\\\").replace(/'/g, "\\'");
}

function safeEqual(a, b) {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  }
  return diff === 0;
}

function jsonResponse(obj) {
  return ContentService.createTextOutput(JSON.stringify(obj))
    .setMimeType(ContentService.MimeType.JSON);
}
