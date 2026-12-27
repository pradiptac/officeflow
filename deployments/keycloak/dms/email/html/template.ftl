<#-- Mail programs understand only old HTML: tables, and styles at each part. No pictures, because most programs hide them. -->
<#macro emailLayout>
<!DOCTYPE html>
<html lang="${locale.language}" dir="${(ltr)?then('ltr','rtl')}">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body style="margin:0;padding:0;background:#f8f9fb;color:#16202e;font-family:system-ui,-apple-system,'Segoe UI',Roboto,Arial,sans-serif;font-size:16px;line-height:1.55">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f8f9fb"><tr><td align="center" style="padding:32px 16px">
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;text-align:left">
    <tr><td style="padding:0 0 16px;font-size:14px;color:#536074"><strong style="color:#16202e">${realmName!''}</strong><br>Document management</td></tr>
    <tr><td style="padding:32px;background:#ffffff;border:1px solid #dce2ea;border-radius:8px">
<#nested>
    </td></tr>
  </table>
</td></tr></table>
</body>
</html>
</#macro>

<#-- One link as a button, and again as text for those whose program does not show it. -->
<#macro action href label>
<table role="presentation" cellpadding="0" cellspacing="0" style="margin:24px 0"><tr><td style="background:#1d4fa0;border-radius:6px">
<a href="${href}" style="display:inline-block;padding:12px 24px;color:#ffffff;font-weight:600;text-decoration:none">${label}</a>
</td></tr></table>
</#macro>

<#macro address href>
<p style="margin:24px 0 0;padding:16px 0 0;border-top:1px solid #dce2ea;font-size:13px;color:#536074">${msg("dmsButtonHelp")}<br><a href="${href}" style="color:#1d4fa0;font-size:11px;line-height:1.4;word-break:break-all">${href}</a></p>
</#macro>
