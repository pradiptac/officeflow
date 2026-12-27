<#ftl output_format="plainText">
${msg("dmsInvitationText", realmName)}

${msg("dmsInvitationNext")}<#if (requiredActions![])?seq_contains("CONFIGURE_TOTP")> ${msg("dmsInvitationPhone")}</#if>

${msg("dmsInvitationButton")}:
${link}

${msg("dmsLinkTime", linkExpirationFormatter(linkExpiration))} ${msg("dmsInvitationLate")}

${msg("dmsInvitationWrong")}

-- 
${realmName}, document management
