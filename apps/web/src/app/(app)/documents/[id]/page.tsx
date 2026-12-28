import { FileX } from "lucide-react";
import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { Comments } from "@/components/comments";
import { Contents } from "@/components/contents";
import { DestructionNotice } from "@/components/destruction";
import { DocumentFields, DocumentTags } from "@/components/document-fields";
import { FieldValue } from "@/components/field-value";
import { Fold } from "@/components/ui/fold";
import { LinkForm } from "@/components/link-form";
import { LocalDate } from "@/components/local-date";
import { MarkRead } from "@/components/mark-read";
import { Pages } from "@/components/pages";
import { PersonField } from "@/components/person-field";
import { Preview } from "@/components/preview";
import { RuleSelect } from "@/components/rule-select";
import { ShareFields } from "@/components/share-fields";
import { TagLinks } from "@/components/tag-links";
import { TaskAnswer } from "@/components/task-answer";
import styles from "@/components/ui.module.css";
import { Actions, Back, Empty, Facts, Intro, PageHead, blank, prose } from "@/components/ui/text";
import { buttonVariants } from "@/components/ui/button";
import { FormField, Hint, Input, Select, Textarea } from "@/components/ui/field";
import { Section } from "@/components/ui/section";
import { Item, ItemContent, ItemList, ItemMeta } from "@/components/ui/item";
import { Badge } from "@/components/ui/badge";
import { MoveDocuments } from "@/components/folders";
import { VersionForm } from "@/components/uploads";
import { WorkflowChoice } from "@/components/workflow-choice";
import { CancelWorkflow, GiveTask, InstanceMarks, WorkflowProgress } from "@/components/workflow-progress";
import { load, loadAll, tryLoad } from "@/lib/api";
import { auditPath } from "@/lib/audit";
import { cn } from "@/lib/cn";
import { classifications, foldersPath, listPath, placeOf } from "@/lib/documents";
import { describeLink, linkProblems } from "@/lib/links";
import { signedIn } from "@/lib/me";
import { rulesFor, withoutEnd } from "@/lib/retention";
import { textNote } from "@/lib/search";
import { size } from "@/lib/storage";
import { inTreeOrder, wayTo } from "@/lib/tree";
import type { Comment, Department, Document, Folders, Group, Instance, InstanceDetails, LegalHold, LinkSettings, Message, MyTask, OutsideLink, Page, RetentionRule, Share, Template, Version, Workflow } from "@/lib/types";
import { hasEnded, request, usableFor } from "@/lib/workflow";

export const metadata: Metadata = { title: "Document" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ version?: string | string[]; comments?: string | string[] }> };

export default async function DocumentPage({ params, searchParams }: Props) {
  const path = `/documents/${encodeURIComponent((await params).id)}`;
  const { me, may } = await signedIn();
  const [document, { versions }, { departments }] = await Promise.all([
    load<Document>(path),
    load<{ versions: Version[] }>(`${path}/versions`),
    load<{ departments: Department[] }>("/departments"),
  ]);
  const { version: wanted, comments: before = "" } = await searchParams;
  const shown = wanted === undefined ? document.version : versions.find((v) => String(v.number) === wanted);
  if (!shown) {
    notFound();
  }
  const { title, department, classification, revision, retention } = document;
  if (document.deleted_at) {
    return (
      <>
        <Back href={listPath({ place: "trash" })}>Trash</Back>
        <h1>{title}</h1>
        <Intro>
          {document.number} is in the trash since <LocalDate value={document.deleted_at} />. To open or change it, restore it first.
        </Intro>
        <DestructionNotice document={document} />
        <Actions>
          <ApiButton method="POST" path={`${path}/restore`} label="Restore" about={title} />
        </Actions>
      </>
    );
  }
  const current = document.workflow && !hasEnded(document.workflow.state) ? document.workflow : null;
  const locked = current?.state === "running"; // only tags and shares can change
  const archived = document.archived_at !== null;
  const holder = may("legal_holds.manage");
  const [{ shares }, groups, { templates }, { tasks }, { instances }, instance, { workflows }, messages, outside, comments, { policies }, { holds }, open, { folders }] = await Promise.all([
    document.can_manage ? load<{ shares: Share[] }>(`${path}/shares`) : { shares: [] },
    document.can_manage || document.can_edit ? loadAll<"groups", Group>("/groups", "groups") : [],
    document.can_edit ? load<{ templates: Template[] }>("/document-templates") : { templates: [] },
    current ? load<Page<"tasks", MyTask>>(`/workflow-tasks?document=${document.id}`) : { tasks: [] },
    document.workflow ? load<{ instances: Instance[] }>(`${path}/workflows`) : { instances: [] },
    current ? load<InstanceDetails>(`/workflow-instances/${current.id}`) : null,
    document.can_edit && !current && !archived ? load<{ workflows: Workflow[] }>("/workflow-templates") : { workflows: [] },
    tryLoad<Page<"notifications", Message>>(`/notifications?show=unread&limit=1&document=${document.id}`),
    document.can_manage ? load<{ links: OutsideLink[]; can_create: boolean; settings: LinkSettings }>(`${path}/external-links`) : null,
    load<Page<"comments", Comment>>(`${path}/comments?${new URLSearchParams({ cursor: String(before) })}`),
    document.can_set_retention ? load<{ policies: RetentionRule[] }>("/retention-policies") : { policies: [] },
    holder ? load<{ holds: LegalHold[] }>(`${path}/legal-holds`) : { holds: [] },
    holder ? loadAll<"holds", LegalHold>("/legal-holds", "holds") : [],
    load<Folders>(foldersPath(placeOf(department?.id))),
  ]);
  const tree = inTreeOrder(departments);
  const old = shown.number !== document.version.number;
  const paths = tree.map(({ id, path }) => ({ id, path }));
  const { template, tags } = document;
  const filled = (template?.fields ?? []).flatMap((field) => {
    const value = document.fields?.[field.key];
    return value === undefined || value === null ? [] : [{ field, value }];
  });
  const usable = usableFor(workflows, template?.id);
  const suggested = usable.find((w) => w.id === templates.find((t) => t.id === template?.id)?.definition?.workflow)?.id;
  const earlier = instances.filter((i) => i.id !== current?.id);
  const note = textNote(shown.text);
  const places = tree.filter((d) => d.can_create || d.id === department?.id);
  const rules = rulesFor(policies, template?.id);
  const others = open.filter((h) => !holds.some((own) => own.id === h.id));
  const mayArchive = document.can_manage && !archived && !current;
  const keeping = mayArchive || archived || document.legal_hold || retention !== null || rules.length > 0 || others.length > 0;
  const withWorkflow = instances.length > 0 || usable.length > 0;
  const withLinks = outside !== null && (outside.links.length > 0 || outside.can_create);
  const mayMove = document.can_manage || (document.can_edit && folders.length > 0 && (department !== null || document.owner.id === me.user.id));
  const mayChange = (document.can_edit && !archived) || document.can_manage || mayMove;
  const way = wayTo(folders, document.folder?.id ?? "");
  const parts = [
    ...(withWorkflow ? [{ id: "part-workflow", name: "Workflow" }] : []),
    { id: "comments", name: "Comments" },
    { id: "part-versions", name: "Versions" },
    ...(document.can_manage ? [{ id: "part-shares", name: "Shared with" }] : []),
    ...(withLinks ? [{ id: "part-links", name: "Links for people outside" }] : []),
    ...(keeping ? [{ id: "part-keeping", name: "Archive and retention" }] : []),
    ...(mayChange ? [{ id: "part-change", name: "Change" }] : []),
  ];
  return (
    <>
      <Back href={document.folder ? listPath({ place: placeOf(department?.id), folder: document.folder.id }) : listPath({ place: department?.id })}>{document.folder?.name ?? department?.name ?? "All documents"}</Back>
      <PageHead>
        <h1>{title}</h1>
        {document.can_download && <a className={buttonVariants()} href={`/api/v1${path}/versions/${shown.number}/content`} download>{old ? `Download version ${shown.number}` : "Download"}</a>}
      </PageHead>
      {messages !== null && messages.notifications.length > 0 && <MarkRead document={document.id} />}
      {old && <Intro>This is version {shown.number}, not the current one. <Link href={path}>Show the current version</Link></Intro>}

      {archived && <Intro>In the archive since <LocalDate value={document.archived_at!} />. Everybody who could see it still can, but nobody can edit it.</Intro>}
      {document.legal_hold && <Intro>Under a legal hold. It cannot be deleted, and its details cannot be changed.</Intro>}

      <DestructionNotice document={document} />

      {tasks.map((t) => (
        <section key={t.id} className={styles.task} aria-label={request(t)}>
          <h2>{request(t)}</h2>
          <p>
            {t.kind === "correct" ? "It was sent back to you. The comments are below under Workflow. When you have changed what is needed, the workflow begins again." : `You are asked in the workflow ${t.workflow}${t.for ? `, instead of ${t.for.name}` : ""}.`}
            {t.due_at && <> Due on <LocalDate value={t.due_at} />.</>}
          </p>
          <TaskAnswer task={t} />
          <Fold title="Give this task to somebody else"><GiveTask task={t.id} goTo="/tasks?answer=given" /></Fold>
        </section>
      ))}

      <div className={cn(styles.sheets, styles.page)}>
        <section aria-label="Preview">
          {document.can_download ? (
            <Preview key={shown.number} path={`/api/v1${path}/versions/${shown.number}/preview`} version={shown} />
          ) : shown.pages ? (
            <>
              <Hint>You can read this document here, but not download it. Your email address stands across each page.</Hint>
              <Pages key={shown.number} path={`${path}/versions/${shown.number}/pages`} name={shown.name} />
            </>
          ) : (
            <Empty icon={FileX} className={blank}>This document is shared with you only for reading here, but this type of file cannot be shown. Ask {document.owner.name} if you need the file.</Empty>
          )}
        </section>
        <div className="self-stretch">
        <section aria-label="Details">
          <Facts className="mt-0">
            <div><dt>Number</dt><dd>{document.number}</dd></div>
            <div><dt>Owner</dt><dd>{document.owner.name}</dd></div>
            <div><dt>Department</dt><dd>{department?.name ?? "None"}</dd></div>
            {way.length > 0 && <div><dt>Folder</dt><dd><Link href={listPath({ place: placeOf(department?.id), folder: document.folder?.id })}>{way.map((f) => f.name).join(" / ")}</Link></dd></div>}
            <div><dt>Seen by</dt><dd>{department ? classifications[classification] : "The owner"}</dd></div>
            <div><dt>Added</dt><dd><LocalDate value={document.created_at} /></dd></div>
            {retention && <div><dt>Kept until</dt><dd>{retention.ends_on ? <><LocalDate value={`${retention.ends_on}T00:00:00`} />{retention.over && " (over)"}</> : withoutEnd(retention)}</dd></div>}
            <div><dt>File</dt><dd>{shown.name} ({size(shown.size)})</dd></div>
          </Facts>
          {note && <Hint className="mt-3">{note}</Hint>}
          {document.description && <p className={prose}>{document.description}</p>}
          <TagLinks tags={tags} />
          {template && (
            <>
              <h2 className="mt-6 mb-3 text-sm">{template.name}</h2>
              {filled.length === 0 ? (
                <Hint>Nothing is filled in.</Hint>
              ) : (
                <Facts className="mt-0">
                  {filled.map(({ field, value }) => (
                    <div key={field.key} data-long={field.type === "textarea" || undefined}>
                      <dt>{field.label}</dt>
                      <dd><FieldValue field={field} value={value} references={document.references ?? {}} /></dd>
                    </div>
                  ))}
                </Facts>
              )}
              {document.can_edit && template.version < template.latest && <Hint>Made with version {template.version} of the template. Version {template.latest} is the newest; you can change to it below under Fields.</Hint>}
            </>
          )}
        </section>
        <div className="sticky top-20 mt-8 max-[52rem]:hidden"><Contents parts={parts} /></div>
      </div>

      <div>
      {withWorkflow && (
        <Section id="part-workflow" title="Workflow" titleId="workflow">
          {instance && (
            <>
              <div className="mb-4 flex flex-wrap items-center gap-2">
                <strong>{instance.name}</strong>
                <InstanceMarks instance={instance} />
                <Link href={`/workflows/${instance.id}`}>History</Link>
              </div>
              <WorkflowProgress instance={instance} />
              {instance.can_cancel && <CancelWorkflow instance={instance} />}
            </>
          )}
          {earlier.length > 0 && (
            <ItemList aria-label="Earlier workflows">
              {earlier.map((i) => (
                <Item key={i.id}>
                  <ItemContent>
                    <Link href={`/workflows/${i.id}`}>{i.name}</Link>
                    <small>Version {i.document_version} of the document</small>
                  </ItemContent>
                  <InstanceMarks instance={i} />
                  <ItemMeta><LocalDate value={i.ended_at ?? i.started_at} /></ItemMeta>
                </Item>
              ))}
            </ItemList>
          )}
          {usable.length > 0 && (
            <Fold title="Start a workflow" open={suggested !== undefined && instances.length === 0}>
              <ApiForm method="POST" path={`${path}/workflows`} submit="Start" done="Started.">
                <WorkflowChoice workflows={usable} suggested={suggested} />
                <p>Until it ends, nobody can change the document, except for its tags and sharing. The people who are asked can see it during that time.</p>
              </ApiForm>
            </Fold>
          )}
        </Section>
      )}

      <Comments document={{ ...document, can_comment: document.can_comment && !archived }} version={shown.number} found={comments} earlier={before !== ""} />

      <Section id="part-versions" title="Versions">
        <ItemList>
          {versions.map((v) => (
            <Item key={v.number}>
              <ItemContent>
                <Link href={v.number === document.version.number ? path : `${path}?version=${v.number}`} aria-current={v.number === shown.number || undefined}>Version {v.number}</Link>
                <small>{v.created_by.name}, <LocalDate value={v.created_at} />, {size(v.size)}</small>
                {v.comment && <span className={prose}>{v.comment}</span>}
              </ItemContent>
              {v.number === document.version.number && <Badge tone="good">Current</Badge>}
              {document.can_download && <a href={`/api/v1${path}/versions/${v.number}/content`} download aria-label={`Download version ${v.number}`}>Download</a>}
            </Item>
          ))}
        </ItemList>
      </Section>

      {document.can_manage && (
        <Section id="part-shares" title="Shared with">
          {shares.length === 0 ? (
            <Empty>Not shared with anyone.</Empty>
          ) : (
            <ItemList>
              {shares.map((s) => (
                <Item key={s.id}>
                  <ItemContent>
                    {shareName(s)}
                    <small>
                      Shared by {s.created_by.name}, <LocalDate value={s.created_at} />
                      {s.expires_at && <>, until <LocalDate value={s.expires_at} /></>}
                      {!s.can_comment && ", without writing comments"}
                    </small>
                  </ItemContent>
                  <Badge>{s.can_edit ? "Can edit" : s.can_download ? "Can download" : "Can only read"}</Badge>
                  <ApiButton method="DELETE" path={`${path}/shares/${s.id}`} label="Stop sharing" about={shareName(s)} question={`Stop sharing ${title} with ${shareName(s)}?`} />
                </Item>
              ))}
            </ItemList>
          )}
          <Fold title="Share this document">
            <ApiForm method="POST" path={`${path}/shares`} submit="Share" done="Shared.">
              <ShareFields groups={groups} departments={paths} pages={document.version.pages} />
              <p>They get a message about it.</p>
            </ApiForm>
          </Fold>
        </Section>
      )}

      {withLinks && (
        <Section id="part-links" title="Links for people outside" titleId="outside">
          {outside.links.length === 0 ? (
            <Empty>There is no link to this document.</Empty>
          ) : (
            <ItemList>
              {outside.links.map((l) => (
                <Item key={l.id}>
                  <ItemContent>
                    <Link href={`${path}/links/${l.id}`}>{l.name || "Link without a note"}</Link>
                    <small>{describeLink(l)}</small>
                    <small>
                      By {l.created_by.name}, <LocalDate value={l.created_at} />, until <LocalDate value={l.expires_at} />
                      {l.last_visit ? <>. Last opened <LocalDate value={l.last_visit} time /></> : ". Not opened yet"}
                    </small>
                  </ItemContent>
                  <Badge tone={l.problem ? "bad" : "good"}>{l.problem ? linkProblems[l.problem] : "Works"}</Badge>
                  {l.problem !== "revoked" && l.problem !== "expired" && (
                    <ApiButton
                      method="DELETE"
                      path={`${path}/external-links/${l.id}`}
                      label="Revoke"
                      about={l.name || "link without a note"}
                      question="Revoke this link?"
                      detail="It stops at once and cannot be switched on again. Files that somebody has already downloaded stay with them."
                    />
                  )}
                </Item>
              ))}
            </ItemList>
          )}
          {outside.can_create && (
            <Fold title="Create a link">
              <LinkForm key={`${classification} ${outside.settings.protected} ${document.version.pages}`} path={`${path}/external-links`} version={document.version.number} pages={document.version.pages} confidential={classification === "confidential"} settings={outside.settings} />
            </Fold>
          )}
        </Section>
      )}

      {keeping && (
        <Section id="part-keeping" title="Archive and retention" titleId="keeping">
          <Intro className="mb-4">
            {retention ? <>The rule <strong>{retention.name}</strong> says how long this document is kept. When the time is over, it is not deleted by itself. Then somebody can ask to destroy it, and another person has to approve that.</> : "No rule says how long this document is kept."}
          </Intro>
          {holds.length > 0 && (
            <ItemList aria-label="Legal holds">
              {holds.map((h) => (
                <Item key={h.id}>
                  <ItemContent><Link href={`/retention/holds/${h.id}`}>{h.name}</Link><small>{h.reason}</small></ItemContent>
                  <Badge tone="warn">Legal hold</Badge>
                  <ApiButton method="DELETE" path={`${path}/legal-holds/${h.id}`} label="Take out" about={h.name} question={`Take ${title} out of ${h.name}?`} detail="This hold does not protect it any more. It goes on for the other documents." />
                </Item>
              ))}
            </ItemList>
          )}
          {document.can_set_retention && (rules.length > 0 || retention) && (
            <Fold title={retention ? "Choose another rule" : "Choose a rule"}>
              <ApiForm method="PUT" path={`${path}/retention-policy`} submit="Save rule" done="Saved." keep>
                <FormField>
                  Rule
                  <RuleSelect rules={rules} current={retention} none="No rule" />
                </FormField>
              </ApiForm>
            </Fold>
          )}
          {others.length > 0 && (
            <Fold title="Put it under a legal hold">
              <ApiForm method="POST" path={`${path}/legal-holds`} submit="Add to this hold" done="The document is under the legal hold.">
                <FormField>
                  Legal hold
                  <Select name="hold_id" required defaultValue="">
                    <option value="" disabled>Choose a legal hold</option>
                    {others.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
                  </Select>
                </FormField>
                <p>Until the hold ends, nobody can delete the document or change its details. Everybody who can see the document learns that there is a legal hold, but not which one.</p>
              </ApiForm>
            </Fold>
          )}
          {(mayArchive || (archived && document.can_set_retention)) && (
            <Actions>
              {archived ? (
                <ApiButton method="DELETE" path={`${path}/archive`} label="Take out of the archive" about={title} question={`Take ${title} out of the archive?`} detail="Then it can be edited again." />
              ) : (
                <ApiButton method="POST" path={`${path}/archive`} label="Archive" about={title} question={`Archive ${title}?`} detail="Then nobody can edit it, add versions or write comments. Only people who look after retention can take it out again." />
              )}
            </Actions>
          )}
        </Section>
      )}

      {mayChange && (
        <Section id="part-change" title="Change">
          {archived && <Intro className="mb-4">In the archive only its place, its owner and sharing can be changed.</Intro>}
          {document.legal_hold && !archived && !locked && <Intro className="mb-4">During the legal hold you can add versions, but not change title, fields and tags.</Intro>}
          {locked && <Intro className="mb-4">While the workflow is running, only the folder, tags and sharing can be changed.</Intro>}
          {document.can_edit && !locked && !archived && <Fold title="Add a new version"><VersionForm document={document.id} /></Fold>}
          {document.can_edit && !locked && !archived && !document.legal_hold && (
            <>
              <Fold title="Title and description">
                <ApiForm method="PATCH" path={path} fixed={{ revision }} submit="Save" done="Saved." keep>
                  <FormField>
                    Title
                    <Input name="title" defaultValue={title} required maxLength={500} autoComplete="off" />
                  </FormField>
                  <FormField>
                    Description
                    <Textarea name="description" data-as="text" defaultValue={document.description} rows={4} maxLength={5000} />
                  </FormField>
                </ApiForm>
              </Fold>
              {(template || templates.length > 0) && <Fold title="Fields"><DocumentFields document={document} templates={templates} departments={paths} groups={groups} /></Fold>}
            </>
          )}
          {document.can_edit && !archived && !document.legal_hold && <Fold title="Tags"><DocumentTags key={tags.map((t) => t.id).join()} document={document} /></Fold>}
          {mayMove && (
            <Fold title="Folder">
              <MoveDocuments key={document.folder?.id} documents={[document]} places={places} />
            </Fold>
          )}
          {document.can_manage && !locked && (
            <>
              <Fold title="Department and who can see it">
                <ApiForm method="PATCH" path={path} fixed={{ revision }} submit="Save access" done="Saved." keep>
                  <FormField>
                    Department
                    <Select name="department_id" defaultValue={department?.id ?? ""}>
                      <option value="">None, only for the owner</option>
                      {places.map((d) => <option key={d.id} value={d.id}>{d.path}</option>)}
                    </Select>
                  </FormField>
                  <FormField>
                    Seen by
                    <Select name="classification" defaultValue={classification}>
                      <option value="internal">Everyone in the department</option>
                      <option value="confidential">Confidential: only owner, managers and people with a role</option>
                    </Select>
                  </FormField>
                  <p>The number stays the same. People it is shared with keep their access. You may lose yours.</p>
                </ApiForm>
              </Fold>
              <Fold title="Give it to another owner">
                <ApiForm method="PATCH" path={path} fixed={{ revision }} submit="Change owner" done="The document has a new owner.">
                  <PersonField label="New owner" name="owner_id" />
                  <p>{document.owner.name} may lose access.</p>
                </ApiForm>
              </Fold>
              {!current && !archived && !document.legal_hold && <Actions>
                <ApiButton
                  method="DELETE"
                  path={path}
                  label="Move to trash"
                  about={title}
                  question={`Move ${title} to the trash?`}
                  detail="Nobody can open it there. You can restore it at any time."
                  goTo={listPath({ place: department?.id })}
                />
              </Actions>}
            </>
          )}
        </Section>
      )}
      {may("audit.view") && <p className="mt-3"><Link href={auditPath({ document: document.number })}>What happened with this document</Link></p>}
      </div>
      </div>
    </>
  );
}

const shareName = (s: Share) => (s.kind === "group" ? `Group ${s.with.name}` : s.kind === "department" ? `Members of ${s.with.name}` : s.with.name);
