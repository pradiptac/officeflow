<#import "template.ftl" as layout>
<@layout.emailLayout>
<h1 style="margin:0 0 16px;font-size:22px;line-height:1.3">${msg("dmsInvitationTitle")}</h1>
<p style="margin:0 0 12px">${msg("dmsInvitationText", realmName)}</p>
<p style="margin:0">${msg("dmsInvitationNext")}<#if (requiredActions![])?seq_contains("CONFIGURE_TOTP")> ${msg("dmsInvitationPhone")}</#if></p>
<@layout.action href=link label=msg("dmsInvitationButton")/>
<p style="margin:0 0 12px">${msg("dmsLinkTime", linkExpirationFormatter(linkExpiration))} ${msg("dmsInvitationLate")}</p>
<p style="margin:0">${msg("dmsInvitationWrong")}</p>
<@layout.address href=link/>
</@layout.emailLayout>
