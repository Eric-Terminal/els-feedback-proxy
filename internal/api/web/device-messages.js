"use strict";
const apiBase = "/v1/admin/device-messages";
const byID = (id) => document.getElementById(id);
const statuses = { pending: "等待回答", answered: "已回答", dismissed: "用户不再回答", closed: "后台已关闭" };
let records = [];
let selectedKey = null;
let loading = false;
let hasLoaded = false;

async function api(path = "", options = {}) {
  const response = await fetch(apiBase + path, {
    ...options, credentials: "same-origin", cache: "no-store",
    headers: { "Content-Type": "application/json" },
  });
  if (response.status === 401) {
    window.location.reload();
    throw new Error("管理会话已过期");
  }
  if (response.status === 204) return null;
  const result = await response.json();
  if (!response.ok) throw new Error(result.error || "请求失败，请重新登录后重试。");
  return result;
}

function notice(message) { byID("status").textContent = message; }
function element(tag, text, parent) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  parent.append(node);
  return node;
}

async function refresh() {
  if (loading) return;
  loading = true;
  try {
    records = (await api()).records;
    if (!hasLoaded && records.length) selectedKey = records[0].key;
    hasLoaded = true;
    renderRecords();
    if (selectedKey) showDetail(records.find((record) => record.key === selectedKey));
  } catch (error) { notice(error.message); }
  finally { loading = false; }
}

function renderRecords() {
  const parent = byID("records");
  parent.replaceChildren();
  const query = byID("search").value.trim().toLowerCase();
  for (const record of records) {
    if (![record.device_id, record.title, record.note || "", String(record.issue_number || "")].some((value) => value.toLowerCase().includes(query))) continue;
    const button = element("button", undefined, parent);
    button.type = "button";
    button.className = "record-card";
    button.setAttribute("aria-current", String(record.key === selectedKey));
    const heading = element("div", undefined, button); heading.className = "record-card-header";
    element("strong", record.title, heading);
    const metadata = element("div", undefined, button); metadata.className = "record-card-meta";
    element("span", statuses[record.status], metadata);
    element("span", new Date(record.created_at).toLocaleDateString(), metadata);
    button.addEventListener("click", () => { selectedKey = record.key; renderRecords(); showDetail(record); });
  }
  if (!parent.childElementCount) element("p", "没有匹配的留言。", parent);
}

function showDetail(record) {
  const parent = byID("detail");
  parent.replaceChildren();
  parent.hidden = !record;
  byID("message-form").hidden = Boolean(record);
  byID("new-message").hidden = !record;
  byID("editor-title").textContent = record ? "留言详情" : "新留言";
  if (!record) { selectedKey = null; return; }
  const heading = element("div", undefined, parent); heading.className = "results-heading";
  element("h2", record.title, heading);
  const status = element("span", statuses[record.status], heading); status.className = "save-state";
  if (record.description) element("p", record.description, parent);
  const metadata = element("details", undefined, parent); metadata.className = "device-message-metadata";
  element("summary", "设备与内部备注", metadata);
  element("p", "设备：" + record.device_id, metadata);
  if (record.issue_number) element("p", "关联工单：#" + record.issue_number, metadata);
  element("p", "内部备注：" + (record.note || "无"), metadata);
  for (const question of record.questions) {
    const block = element("section", undefined, parent); block.className = "device-message-answer";
    element("h3", question.question, block);
    const answer = record.response?.answers?.find((item) => item.question_id === question.id);
    const values = (answer?.selected_option_ids || []).map((id) => question.options.find((option) => option.id === id)?.label || id);
    if (answer?.other_text) values.push(answer.other_text);
    element("p", values.join("；") || "未回答", block);
  }
  if (record.closed_at) { const closed = element("p", "结束于 " + new Date(record.closed_at).toLocaleString(), parent); closed.className = "save-state"; }
  const actions = element("div", undefined, parent); actions.className = "form-actions";
  const followup = element("button", "再次留言", actions);
  followup.type = "button";
  followup.className = "button button-primary";
  followup.addEventListener("click", () => {
    openComposer();
    byID("device-id").value = record.device_id;
    byID("issue-number").value = record.issue_number || "";
    byID("title").focus();
  });
  if (record.status === "pending") actionButton(actions, "关闭留言", record, "/close", "POST", "关闭后，用户将无法再回答这条留言。继续？");
  actionButton(actions, "删除", record, "", "DELETE", "将永久删除此留言和其中的私密回答。继续？");
}

function openComposer() {
  selectedKey = null;
  byID("message-form").reset();
  byID("questions").replaceChildren();
  showDetail(null);
  renderRecords();
  byID("device-id").focus();
}

function actionButton(parent, label, record, suffix, method, confirmation) {
  const button = element("button", label, parent);
  button.type = "button";
  button.className = method === "DELETE" ? "button button-danger" : "button button-secondary";
  button.addEventListener("click", async () => {
    if (!window.confirm(confirmation)) return;
    button.disabled = true;
    try { await api("/" + record.key + suffix, { method }); notice("操作已完成。"); await refresh(); }
    catch (error) { notice(error.message); button.disabled = false; }
  });
}

byID("add-question").addEventListener("click", () => {
  if (byID("questions").children.length >= 10) { notice("最多添加 10 个问题。"); return; }
  const field = element("fieldset", undefined, byID("questions"));
  field.className = "question-card";
  element("legend", "问题", field);
  const label = element("label", "问题内容", field);
  const prompt = element("input", undefined, label);
  prompt.required = true; prompt.maxLength = 500; prompt.dataset.field = "question";
  const typeLabel = element("label", "回答方式", field);
  const type = element("select", undefined, typeLabel);
  type.dataset.field = "type";
  for (const [value, text] of [["text", "文字输入"], ["single_select", "单选"], ["multi_select", "多选"]]) {
    const option = element("option", text, type); option.value = value;
  }
  const optionsLabel = element("label", "选项（每行一个，最多 20 个）", field);
  const options = element("textarea", undefined, optionsLabel);
  options.dataset.field = "options"; options.rows = 3; options.maxLength = 4019;
  optionsLabel.hidden = true;
  const otherLabel = element("label", "允许补充文字", field);
  otherLabel.className = "switch-row";
  const other = element("input", undefined, otherLabel);
  other.type = "checkbox"; other.checked = true; other.dataset.field = "other"; otherLabel.hidden = true;
  const requiredLabel = element("label", "必答", field);
  requiredLabel.className = "switch-row";
  const required = element("input", undefined, requiredLabel);
  required.type = "checkbox"; required.checked = true; required.dataset.field = "required";
  type.addEventListener("change", () => {
    optionsLabel.hidden = otherLabel.hidden = type.value === "text";
    options.required = type.value !== "text";
  });
  const remove = element("button", "删除问题", field);
  remove.type = "button"; remove.className = "button button-secondary";
  remove.addEventListener("click", () => field.remove());
});

byID("message-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  const questions = Array.from(byID("questions").children).map((field, index) => {
    const get = (name) => field.querySelector(`[data-field="${name}"]`);
    const textOnly = get("type").value === "text";
    return {
      id: "q" + (index + 1), question: get("question").value.trim(),
      type: textOnly ? "single_select" : get("type").value,
      options: textOnly ? [] : get("options").value.split("\n").map((line) => line.trim()).filter(Boolean).map((label, i) => ({ id: "o" + (i + 1), label })),
      allow_other: textOnly || get("other").checked, required: get("required").checked,
    };
  });
  byID("send").disabled = true;
  try {
    const result = await api("", { method: "POST", body: JSON.stringify({
      device_id: byID("device-id").value.trim(), issue_number: Number(byID("issue-number").value || 0),
      note: byID("note").value, title: byID("title").value, description: byID("description").value, questions,
    }) });
    selectedKey = result.record.key;
    byID("message-form").reset(); byID("questions").replaceChildren();
    notice("留言已发送，等待用户下次启动应用。回答成功后自动结束。");
    await refresh();
  } catch (error) { notice(error.message); }
  finally { byID("send").disabled = false; }
});
byID("refresh").addEventListener("click", refresh);
byID("new-message").addEventListener("click", openComposer);
byID("search").addEventListener("input", renderRecords);
refresh();
