<#import "template.ftl" as layout>
<@layout.emailLayout>
<h1 style="margin:0 0 16px;font-size:22px;line-height:1.3">${msg("dmsPasswordTitle")}</h1>
<p style="margin:0">${msg("dmsPasswordText", realmName)}</p>
<@layout.action href=link label=msg("dmsPasswordTitle")/>
<p style="margin:0 0 12px">${msg("dmsLinkTime", linkExpirationFormatter(linkExpiration))}</p>
<p style="margin:0">${msg("dmsPasswordWrong")}</p>
<@layout.address href=link/>
</@layout.emailLayout>
