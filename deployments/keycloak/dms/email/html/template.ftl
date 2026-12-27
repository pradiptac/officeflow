<#-- Mail programs understand only old HTML: tables, and styles at each part. No pictures, because most programs hide them. -->
<#macro emailLayout>
<!DOCTYPE html>
<html lang="${locale.language}" dir="${(ltr)?then('ltr','rtl')}">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"></head>
<body style="margin:0;padding:0;background:#f1f0fd;color:#181a3d;font-family:system-ui,-apple-system,'Segoe UI',Roboto,Arial,sans-serif;font-size:16px;line-height:1.55">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f1f0fd"><tr><td align="center" style="padding:32px 16px">
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;text-align:left">
    <tr><td style="padding:0 0 16px;font-size:14px;color:#5a5b7e"><strong style="color:#181a3d">${realmName!''}</strong><br>Document management</td></tr>
    <tr><td style="padding:32px;background:#ffffff;border-radius:16px">
<#nested>
    </td></tr>
  </table>
</td></tr></table>
</body>
</html>
</#macro>

<#-- One link as a button, and again as text for those whose program does not show it. -->
<#macro action href label>
<table role="presentation" cellpadding="0" cellspacing="0" style="margin:24px 0"><tr><td style="background:#cdf96a;border-radius:10px">
<a href="${href}" style="display:inline-block;padding:12px 24px;color:#181a3d;font-weight:600;text-decoration:none">${label}</a>
</td></tr></table>
</#macro>

<#macro address href>
<p style="margin:24px 0 0;padding:16px 0 0;border-top:1px solid #dfdcf5;font-size:13px;color:#5a5b7e">${msg("dmsButtonHelp")}<br><a href="${href}" style="color:#5a43cf;font-size:11px;line-height:1.4;word-break:break-all">${href}</a></p>
</#macro>
