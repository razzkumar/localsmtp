import assert from "node:assert/strict";
import { test } from "node:test";
import { buildRoute, emailDocument, forwardDraft, outgoingBody, parseRoute, replyDraft } from "./lib.ts";
import type { Attachment, MessageDetail } from "./types.ts";

const emails = ["me@x.com", "a+b/c@x.com"];

test("routes survive a round trip", () => {
  for (const email of emails) {
    assert.deepEqual(parseRoute(buildRoute(email, "all", "id-1"), emails), { email, box: "all", id: "id-1" });
    assert.deepEqual(parseRoute(buildRoute(email, "sent"), emails), { email, box: "sent", id: null });
  }
});

test("unknown or broken routes fall back to the first inbox", () => {
  for (const hash of ["", "#/", "#/stranger@x.com/nowhere", "#/%E0%A4%A/inbox"]) {
    assert.deepEqual(parseRoute(hash, emails), { email: "me@x.com", box: "inbox", id: null });
  }
});

test("a link opened from another mailbox still shows the message", () => {
  assert.equal(parseRoute("#/stranger@x.com/inbox/id-1", emails).id, "id-1");
});

test("inline images point at their own attachment", () => {
  const image = (id: number, contentId: string) => ({ id, contentId }) as Attachment;
  const html = '<img src="cid:logo"><img src="cid:logo2@x"><img src="cid:logo2%40x"><img src="cid:logo3"><p>$&</p>';
  assert.ok(
    emailDocument(html, [image(1, "logo"), image(2, "logo2@x"), image(3, "")], ({ id }) => `/a/${id}`).endsWith(
      '<img src="/a/1"><img src="/a/2"><img src="/a/2"><img src="cid:logo3"><p>$&</p>',
    ),
  );
});

test("reply and forward drafts", () => {
  const message = {
    from: "you@x.com", fromName: "You", to: ["me@x.com"], subject: "Re: Hi", text: "one\r\ntwo\r\n", html: "<p>one</p>",
    createdAt: "2026-01-02T03:04:05Z", attachments: [],
  } as MessageDetail;
  const reply = replyDraft(message, "me@x.com");
  assert.equal(reply.to, "you@x.com");
  assert.equal(reply.subject, "Re: Hi");
  assert.ok(reply.text.endsWith("You wrote:\n> one\n> two"));
  assert.equal(replyDraft({ ...message, from: "me@x.com" }, "me@x.com").to, "me@x.com");
  const forward = forwardDraft(message);
  assert.equal(forward.to, "");
  assert.equal(forward.subject, "Fwd: Re: Hi");
  const sent = outgoingBody({ ...forward, text: `see <this>${forward.text}` });
  for (const body of [sent.text, sent.html]) {
    assert.match(body, /^.*see (<|&lt;)this(>|&gt;)\n\n-+ Forwarded message -+\nFrom: You/);
  }
  assert.ok(sent.text.endsWith("one\r\ntwo\r\n"));
  assert.ok(sent.html.endsWith("<p>one</p>"));
  assert.equal(outgoingBody(forwardDraft({ ...message, html: "" })).html, "");
  assert.deepEqual(outgoingBody({ ...reply, html: "<b>x</b>" }), { text: reply.text, html: "<b>x</b>" });
});
