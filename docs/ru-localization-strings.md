# Русская локализация: таблица строк на согласование

Срез: `e032162e`. **Добавить перевод — 58; исправить в словаре — 271; изменить вывод или стартовые данные — 40.** Это все отсутствующие ключи и кандидаты, отобранные по [аудиту](ru-localization-audit.md) и при разборе терминов по отдельным ключам. Варианты в последнем столбце предложены для обсуждения.

В первом разделе английский текст взят из исходного словаря. Некоторые ключи пока не вызываются; их наличие в таблице не означает, что строка видна пользователю. Для исправлений, затрагивающих структуру сообщения, разметку или параметры ICU, при внедрении нужно сверить вызов; кандидат в таблице передаёт предлагаемую формулировку.

## Добавить перевод — 58

| Ключ | Исходный EN | Предлагаемый RU |
| --- | --- | --- |
| [`collection.invite_create_blocked`](../frontend/locales/en.json#L10) | New invitations cannot be created while this collection is inactive or awaiting activation. Existing invitations can still be revoked. | Пока коллекция неактивна или ожидает активации, создавать приглашения нельзя. Уже выданные приглашения можно отозвать. |
| [`collection.invite_recipient_email`](../frontend/locales/en.json#L73) | Recipient email | Адрес электронной почты получателя |
| [`collection.no_collections.cloud_message`](../frontend/locales/en.json#L31) | This hosted instance is provisioned by the operator. Ask for an invitation to your household collection. | У вас пока нет коллекций. Попросите владельца коллекции прислать вам приглашение. |
| [`collection.owner_invitation.accepted`](../frontend/locales/en.json#L39) | Collection ownership confirmed. | Вы подтвердили, что являетесь владельцем коллекции. |
| [`collection.owner_invitation.conflict`](../frontend/locales/en.json#L40) | This invitation is already associated with another account or was already confirmed. | Приглашение уже связано с другим аккаунтом или было подтверждено ранее. |
| [`collection.owner_invitation.failed`](../frontend/locales/en.json#L41) | The owner invitation could not be confirmed. Try again later. | Не удалось подтвердить приглашение владельца. Попробуйте ещё раз позже. |
| [`collection.owner_invitation.invalid`](../frontend/locales/en.json#L42) | This owner invitation is invalid or has expired. | Приглашение владельца недействительно или срок его действия истёк. |
| [`collection.status.active`](../frontend/locales/en.json#L46) | Active | Активна |
| [`collection.status.active_body`](../frontend/locales/en.json#L47) | Ordinary access is available. | Коллекция доступна. |
| [`collection.status.closed`](../frontend/locales/en.json#L48) | Closed | Закрыта |
| [`collection.status.closed_body`](../frontend/locales/en.json#L49) | The collection closure window has ended. Ordinary access and exports are no longer available. | Срок выгрузки истёк. Коллекция и выгрузка её данных недоступны. |
| [`collection.status.closed_title`](../frontend/locales/en.json#L50) | Collection closed | Коллекция закрыта |
| [`collection.status.closing`](../frontend/locales/en.json#L51) | Closing | Закрывается |
| [`collection.status.closing_body`](../frontend/locales/en.json#L52) | The collection is closing. Ordinary access is blocked while the owner can still export its data until the closure deadline. | Доступ к коллекции закрыт. До истечения срока выгрузки владелец может скачать данные коллекции. |
| [`collection.status.closing_title`](../frontend/locales/en.json#L53) | Collection closing | Коллекция закрывается |
| [`collection.status.export`](../frontend/locales/en.json#L54) | Export data | Выгрузить данные |
| [`collection.status.inactive`](../frontend/locales/en.json#L55) | Inactive | Доступ приостановлен |
| [`collection.status.inactive_body`](../frontend/locales/en.json#L56) | Ordinary access is blocked while the owner's commercial scope is inactive. The owner can still manage the collection or export its data. | Доступ к коллекции приостановлен. Владелец по-прежнему может управлять коллекцией и выгрузить её данные. |
| [`collection.status.inactive_title`](../frontend/locales/en.json#L57) | Collection inactive | Доступ к коллекции приостановлен |
| [`collection.status.label`](../frontend/locales/en.json#L58) | Status | Статус |
| [`collection.status.manage`](../frontend/locales/en.json#L59) | Manage collection | Управлять коллекцией |
| [`collection.status.unconfirmed`](../frontend/locales/en.json#L60) | Awaiting activation | Ожидает активации |
| [`collection.status.unconfirmed_body`](../frontend/locales/en.json#L61) | Ordinary access opens after the owner's first commercial scope is confirmed. | Коллекция станет доступна после активации доступа владельца. |
| [`collection.status.unconfirmed_title`](../frontend/locales/en.json#L62) | Collection awaiting activation | Коллекция ожидает активации |
| [`components.collection.invite_create_modal.toast.recipient_required`](../frontend/locales/en.json#L116) | Enter the recipient's email address. | Укажите адрес электронной почты получателя. |
| [`components.collection.preparation.confirm`](../frontend/locales/en.json#L120) | Confirm Collection | Подтвердить |
| [`components.collection.preparation.message`](../frontend/locales/en.json#L121) | An operator prepared this collection for your account. Confirm it to start using it. | Для вашего аккаунта подготовили коллекцию. Подтвердите, что она ваша, чтобы начать пользоваться ею. |
| [`components.collection.preparation.title`](../frontend/locales/en.json#L122) | Confirm Prepared Collection | Подтвердите, что вы владелец коллекции |
| [`components.global.password_score.does_not_meet_requirement`](../frontend/locales/en.json#L290) | Doesn't meet password strength requirement | Пароль недостаточно надёжный |
| [`global.corresponding_source.body`](../frontend/locales/en.json#L482) | ThingAtlas is free software. Download the exact source for this deployment (version {version}, commit {commit}), including the hosted integration code and build and installation instructions, free of charge. | ThingAtlas — свободное ПО. Вы можете бесплатно скачать исходный код именно этой сборки (версия {version}, коммит {commit}), включая код интеграции с облачным сервисом и инструкции по сборке и установке. |
| [`global.corresponding_source.link`](../frontend/locales/en.json#L483) | Download the Corresponding Source | Скачать исходный код |
| [`global.corresponding_source.title`](../frontend/locales/en.json#L484) | Corresponding Source | Исходный код этой версии |
| [`global.entity_types`](../frontend/locales/en.json#L499) | Entity Types | Типы объектов |
| [`global.results`](../frontend/locales/en.json#L521) | Results | Результаты |
| [`index.confirming_owner_invitation`](../frontend/locales/en.json#L553) | Confirm your collection ownership | Подтвердите, что вы владелец коллекции |
| [`index.existing_account`](../frontend/locales/en.json#L561) | Already have an account? | Уже есть аккаунт? |
| [`index.toast.member_account_exists`](../frontend/locales/en.json#L581) | An account with this email already exists. Sign in to accept the invitation. | На этот адрес уже зарегистрирован аккаунт. Войдите, чтобы принять приглашение. |
| [`index.toast.owner_account_exists`](../frontend/locales/en.json#L590) | An account with this email already exists. Sign in to confirm the owner invitation. | На этот адрес уже зарегистрирован аккаунт. Войдите, чтобы подтвердить приглашение владельца. |
| [`index.toast.owner_invitation_failed`](../frontend/locales/en.json#L591) | The owner invitation could not be accepted. Check the link or ask the operator for a new one. | Не удалось принять приглашение владельца. Проверьте ссылку или обратитесь за новым приглашением. |
| [`items.asc`](../frontend/locales/en.json#L600) | Ascending | По возрастанию |
| [`items.desc`](../frontend/locales/en.json#L610) | Descending | По убыванию |
| [`items.match_all_tags`](../frontend/locales/en.json#L652) | Require All Selected Tags | Учитывать только предметы со всеми выбранными метками |
| [`items.no_saved_searches`](../frontend/locales/en.json#L659) | No saved searches | Сохранённых поисков пока нет |
| [`items.saved_search_name`](../frontend/locales/en.json#L680) | Save search as... | Название сохранённого поиска… |
| [`items.saved_searches`](../frontend/locales/en.json#L681) | Saved Searches | Сохранённые поиски |
| [`items.tip_4`](../frontend/locales/en.json#L695) | Search matches names, descriptions, serial and model numbers, manufacturers, notes, purchase sources, tag names, and custom field values. Every word must match somewhere; wrap words in double quotes to match an exact phrase. | Поиск проверяет названия, описания, серийные номера, номера моделей, производителей, заметки, продавцов, названия меток и значения пользовательских полей. Каждое слово запроса должно встретиться хотя бы в одном из этих полей. Возьмите фразу в двойные кавычки, чтобы найти её целиком. |
| [`items.toast.attachment_too_large`](../frontend/locales/en.json#L702) | Attachment is too large: it exceeds the server's upload size limit | Файл превышает допустимый размер вложения. |
| [`items.toast.saved_search_deleted`](../frontend/locales/en.json#L724) | Saved search deleted | Сохранённый поиск удалён |
| [`items.toast.saved_search_name_required`](../frontend/locales/en.json#L725) | Saved search name is required | Укажите название сохранённого поиска |
| [`items.toast.saved_search_saved`](../frontend/locales/en.json#L726) | Search saved | Поиск сохранён |
| [`languages.el-GR`](../frontend/locales/en.json#L772) | Greek | Греческий |
| [`profile.api_key_default_expiration`](../frontend/locales/en.json#L859) | Keys expire after 30 days unless you set a date. | Если не указать дату, ключ будет действовать 30 дней. |
| [`profile.delete_account_hosted_sub`](../frontend/locales/en.json#L871) | Delete your account. Any collections you own must be closed first. Other collections are preserved. | Перед удалением аккаунта необходимо закрыть все принадлежащие вам коллекции. Другие коллекции сохранятся. |
| [`profile.logout_all_confirm`](../frontend/locales/en.json#L881) | This signs you out on every device, including this one. You will need to log in again. Continue? | Вы выйдете из ThingAtlas на всех устройствах, включая это. Чтобы продолжить работу, войдите снова. Продолжить? |
| [`profile.logout_all_devices`](../frontend/locales/en.json#L882) | Log Out of All Devices | Выйти на всех устройствах |
| [`profile.toast.close_collections_before_delete`](../frontend/locales/en.json#L909) | Contact the operator to close your collections before deleting your account. | Чтобы закрыть свои коллекции перед удалением аккаунта, обратитесь в поддержку. |
| [`profile.toast.failed_logout_all`](../frontend/locales/en.json#L912) | Failed to sign out of all devices. | Не удалось выйти на всех устройствах. |
| [`profile.toast.logout_all_success`](../frontend/locales/en.json#L917) | Signed out of all devices. | Вы вышли на всех устройствах. |

## Унифицировать термины — 132

Решения, от которых зависит эта группа: «предмет», «место хранения», «тип объекта», «инвентарный номер», «этикетка».

| Ключ | Текущий RU | Предлагаемый RU |
| --- | --- | --- |
| [`collection.tabs.entity_types`](../frontend/locales/ru.json#L38) | Типы сущностей | Типы объектов |
| [`components.app.import_dialog.description`](../frontend/locales/ru.json#L56) | Импортируйте CSV-файл, содержащий ваши предметы, ярлыки и местоположения. Для получения информации о требуемом формате <br>см. документацию. | Импортируйте предметы, метки и места хранения из файла. Требования к формату см. в документации. |
| [`components.entity.create_modal.parent_item`](../frontend/locales/ru.json#L129) | Родительский элемент | Родительский предмет |
| [`components.entity.create_modal.toast.failed_load_parent`](../frontend/locales/ru.json#L138) | Не удалось загрузить родительский элемент — выберите вручную | Не удалось загрузить родительский предмет. Выберите его вручную. |
| [`components.entity.create_modal.toast.please_select_entity_type`](../frontend/locales/ru.json#L140) | Пожалуйста, выберите тип сущности. | Выберите тип объекта. |
| [`components.entity.create_modal.toast.please_select_location`](../frontend/locales/ru.json#L141) | Выберите местоположение. | Выберите место хранения. |
| [`components.entityTypes.confirm.convert_item_to_location`](../frontend/locales/ru.json#L169) | Преобразование типа предмета в тип локации приведет к потере полей для сущностей, использующих этот тип. Вы уверены, что хотите продолжить? | Если изменить тип предмета на тип места хранения, у объектов этого типа будут удалены поля. Продолжить? |
| [`components.entityTypes.create_dialog.is_container_location_type_label`](../frontend/locales/ru.json#L174) | Является контейнером / типом локации | Является местом хранения |
| [`components.entityTypes.create_dialog.title`](../frontend/locales/ru.json#L176) | Создать тип сущности | Создать тип объекта |
| [`components.entityTypes.page.empty_button`](../frontend/locales/ru.json#L180) | Создать тип сущности | Создать тип объекта |
| [`components.entityTypes.page.empty_title`](../frontend/locales/ru.json#L181) | Типы сущностей еще не определены. | Типов объектов пока нет. |
| [`components.entityTypes.page.title`](../frontend/locales/ru.json#L182) | Типы сущностей | Типы объектов |
| [`components.entityTypes.toasts.create_failed`](../frontend/locales/ru.json#L185) | Не удалось создать запись | Не удалось создать тип объекта |
| [`components.entityTypes.toasts.create_success`](../frontend/locales/ru.json#L186) | Тип сущности успешно создан | Тип объекта создан |
| [`components.entityTypes.toasts.delete_confirm_failed`](../frontend/locales/ru.json#L187) | Не удалось удалить тип сущности. Убедитесь, что он не используется сущностями. | Не удалось удалить тип объекта. Убедитесь, что этот тип больше не используется. |
| [`components.entityTypes.toasts.delete_success`](../frontend/locales/ru.json#L188) | Тип сущности успешно удален | Тип объекта удалён |
| [`components.entityTypes.toasts.update_failed`](../frontend/locales/ru.json#L190) | Не удалось обновить тип сущности | Не удалось обновить тип объекта |
| [`components.entityTypes.toasts.update_success`](../frontend/locales/ru.json#L191) | Тип сущности успешно обновлен | Тип объекта обновлён |
| [`components.entityTypes.update_dialog.is_container_location_type_label`](../frontend/locales/ru.json#L195) | Является контейнером / типом локации | Является местом хранения |
| [`components.entityTypes.update_dialog.title`](../frontend/locales/ru.json#L197) | Обновить тип сущности | Изменить тип объекта |
| [`components.item.product_import.error_exception`](../frontend/locales/ru.json#L267) | Ошибка при получении штрих-кода элемента:  | Не удалось получить данные по штрихкоду:  |
| [`components.item.view.change_details.failed_to_update_item`](../frontend/locales/ru.json#L284) | Не удалось обновить элемент | Не удалось обновить предмет |
| [`components.item.view.change_details.title`](../frontend/locales/ru.json#L286) | Изменить данные элемента | Изменить данные предмета |
| [`components.item.view.selectable.items`](../frontend/locales/ru.json#L290) | Элементы | Предметы |
| [`components.item.view.selectable.no_items`](../frontend/locales/ru.json#L291) | Нет элементов для отображения | Нет предметов для отображения |
| [`components.item.view.table.dropdown.change_location`](../frontend/locales/ru.json#L300) | Изменить расположение | Переместить |
| [`components.item.view.table.dropdown.change_location_success`](../frontend/locales/ru.json#L301) | Расположение изменено | Место хранения изменено |
| [`components.item.view.table.dropdown.create_maintenance_item`](../frontend/locales/ru.json#L304) | Создать запись об обслуживании для элемента | Добавить запись об обслуживании предмета |
| [`components.item.view.table.dropdown.create_maintenance_selected`](../frontend/locales/ru.json#L305) | Создать запись об обслуживании для выбранных элементов | Добавить записи об обслуживании выбранных предметов |
| [`components.item.view.table.dropdown.delete_confirmation`](../frontend/locales/ru.json#L307) | Вы уверены, что хотите удалить выбранные элементы? Это действие нельзя отменить. | Удалить выбранные предметы? Это действие нельзя отменить. |
| [`components.item.view.table.dropdown.delete_item`](../frontend/locales/ru.json#L308) | Удалить элемент | Удалить предмет |
| [`components.item.view.table.dropdown.delete_selected`](../frontend/locales/ru.json#L309) | Удалить выбранные элементы | Удалить выбранные предметы |
| [`components.item.view.table.dropdown.duplicate_item`](../frontend/locales/ru.json#L312) | Дублировать элемент | Создать копию предмета |
| [`components.item.view.table.dropdown.duplicate_selected`](../frontend/locales/ru.json#L313) | Дублировать выбранные элементы | Создать копии выбранных предметов |
| [`components.item.view.table.dropdown.error_deleting`](../frontend/locales/ru.json#L314) | Ошибка при удалении элемента | Не удалось удалить предмет |
| [`components.item.view.table.dropdown.error_duplicating`](../frontend/locales/ru.json#L315) | Ошибка при дублировании элемента | Не удалось создать копию предмета |
| [`components.item.view.table.dropdown.view_item`](../frontend/locales/ru.json#L319) | Просмотреть элемент | Открыть предмет |
| [`components.item.view.table.dropdown.view_items`](../frontend/locales/ru.json#L320) | Просмотреть элементы | Открыть предметы |
| [`components.item.view.table.view_item`](../frontend/locales/ru.json#L328) | Просмотр элемента | Открыть предмет |
| [`components.location.create_item`](../frontend/locales/ru.json#L333) | Создать элемент | Создать предмет |
| [`components.location.selector.clear`](../frontend/locales/ru.json#L335) | Сбросить выбор местоположения | Сбросить выбор места хранения |
| [`components.location.selector.no_location_found`](../frontend/locales/ru.json#L336) | Локация не найдена | Места хранения не найдены |
| [`components.location.selector.parent_location`](../frontend/locales/ru.json#L337) | Родительская локация | Место хранения уровнем выше |
| [`components.location.selector.search_location`](../frontend/locales/ru.json#L338) | Поиск локаций | Поиск мест хранения… |
| [`components.location.selector.select_location`](../frontend/locales/ru.json#L339) | Выберите локацию | Выберите место хранения |
| [`components.location.tree.no_locations`](../frontend/locales/ru.json#L342) | Нет доступных местоположений. Добавьте новое, нажав на кнопку Создать. | Мест хранения пока нет. Нажмите «Создать», чтобы добавить первое. |
| [`components.template.form.default_item_values`](../frontend/locales/ru.json#L396) | Значения элементов по умолчанию | Значения полей предмета по умолчанию |
| [`components.template.form.default_location`](../frontend/locales/ru.json#L397) | Местоположение по умолчанию | Место хранения по умолчанию |
| [`components.template.form.item_description`](../frontend/locales/ru.json#L400) | Описание элемента | Описание предмета |
| [`components.template.form.item_name`](../frontend/locales/ru.json#L401) | Название Элемента | Название предмета |
| [`components.template.form.location`](../frontend/locales/ru.json#L403) | Местоположение | Место хранения |
| [`global.create_subitem`](../frontend/locales/ru.json#L448) | Создать вложенный элемент | Создать вложенный предмет |
| [`global.delete_confirm`](../frontend/locales/ru.json#L451) | Действительно хотите удалить этот элемент?  | Удалить эту запись? |
| [`global.entity_type`](../frontend/locales/ru.json#L458) | Тип сущности | Тип объекта |
| [`global.item`](../frontend/locales/ru.json#L466) | Элемент | Предмет |
| [`global.items`](../frontend/locales/ru.json#L467) | Элементы | Предметы |
| [`global.location`](../frontend/locales/ru.json#L470) | Местоположение | Место хранения |
| [`global.locations`](../frontend/locales/ru.json#L471) | Места | Места хранения |
| [`index.dont_join_group`](../frontend/locales/ru.json#L511) | Не хотите ли вступить в группу? | Продолжить без приглашения |
| [`index.joining_group`](../frontend/locales/ru.json#L517) | Вы присоединяетесь к уже существующей группе! | Вас пригласили в коллекцию |
| [`items.asset_id`](../frontend/locales/ru.json#L553) | Инвентарный ID | Инвентарный номер |
| [`items.associated_with_multiple`](../frontend/locales/ru.json#L554) | Этот инвентарный номер связан с несколькими элементами | Этот инвентарный номер связан с несколькими предметами |
| [`items.delete_item_confirm`](../frontend/locales/ru.json#L561) | Вы уверены, что хотите удалить этот элемент? | Удалить этот предмет? |
| [`items.duplicate.prefix_instructions`](../frontend/locales/ru.json#L573) | Этот префикс будет добавлен в начало имени дублирующегося элемента. | Этот текст появится в начале названия копии. |
| [`items.edit.change_entity_type_confirm`](../frontend/locales/ru.json#L578) | Изменение типа сущности может привести к потере данных в полях, которые не являются общими для текущего и нового типов. Вы уверены, что хотите изменить тип? | При смене типа объекта данные из полей, которых нет в новом типе, могут быть потеряны. Изменить тип? |
| [`items.include_archive`](../frontend/locales/ru.json#L594) | Включая архивированные элементы | Включая предметы в архиве |
| [`items.location`](../frontend/locales/ru.json#L599) | Местоположение | Место хранения |
| [`items.no_results`](../frontend/locales/ru.json#L608) | Элементы не найдены | Предметы не найдены |
| [`items.only_with_photo`](../frontend/locales/ru.json#L610) | Только элементы с фото | Только предметы с фото |
| [`items.only_without_photo`](../frontend/locales/ru.json#L611) | Только элементы без фото | Только предметы без фото |
| [`items.parent_item`](../frontend/locales/ru.json#L615) | Родительский элемент | Родительский предмет |
| [`items.query_id`](../frontend/locales/ru.json#L624) | Запрос идентификационного номера актива: { id } | Поиск по инвентарному номеру: {id} |
| [`items.sync_child_locations`](../frontend/locales/ru.json#L638) | Синхронизировать местоположения дочерних элементов | Синхронизировать места хранения вложенных предметов |
| [`items.tip_2`](../frontend/locales/ru.json#L640) | Поисковые запросы с префиксом "#" должны включать в себя ID актива (прим. '#000-001') | Для поиска по инвентарному номеру поставьте перед ним #. Например, «#000-001». |
| [`items.toast.asset_not_found`](../frontend/locales/ru.json#L645) | Элемент не найден | Предмет не найден |
| [`items.toast.child_items_location_no_longer_synced`](../frontend/locales/ru.json#L650) | Местоположения дочерних элементов больше не будут синхронизироваться с этим элементом. | Места хранения вложенных предметов больше не будут синхронизироваться. |
| [`items.toast.child_items_location_synced`](../frontend/locales/ru.json#L651) | Местоположения дочерних элементов синхронизированы с этим элементом | Места хранения вложенных предметов совпадают с местом хранения этого предмета. |
| [`items.toast.child_location_desync`](../frontend/locales/ru.json#L652) | Изменение местоположения отключит синхронизацию с местоположением родительского элемента | Если изменить место хранения, оно перестанет синхронизироваться с местом хранения родительского предмета. |
| [`items.toast.error_loading_parent_data`](../frontend/locales/ru.json#L653) | Что-то пошло не так при попытке загрузить данные родительского элемента | Не удалось загрузить данные родительского предмета |
| [`items.toast.failed_delete_item`](../frontend/locales/ru.json#L656) | Не удалось удалить элемент | Не удалось удалить предмет |
| [`items.toast.failed_duplicate_item`](../frontend/locales/ru.json#L657) | Не удалось дублировать элемент | Не удалось создать копию предмета |
| [`items.toast.failed_load_asset`](../frontend/locales/ru.json#L658) | Не удалось загрузить актив | Не удалось загрузить предмет по инвентарному номеру |
| [`items.toast.failed_load_item`](../frontend/locales/ru.json#L659) | Не удалось загрузить элемент | Не удалось загрузить предмет |
| [`items.toast.failed_load_items`](../frontend/locales/ru.json#L660) | Не удалось загрузить элементы | Не удалось загрузить предметы |
| [`items.toast.failed_save`](../frontend/locales/ru.json#L661) | Не удалось сохранить элемент | Не удалось сохранить предмет |
| [`items.toast.failed_save_no_location`](../frontend/locales/ru.json#L662) | Не удалось сохранить элемент: местоположение не выбрано | Не удалось сохранить предмет: выберите место хранения |
| [`items.toast.failed_search_items`](../frontend/locales/ru.json#L663) | Не удалось найти элементы | Не удалось найти предметы |
| [`items.toast.item_deleted`](../frontend/locales/ru.json#L666) | Элемент удалён | Предмет удалён |
| [`items.toast.item_saved`](../frontend/locales/ru.json#L667) | Элемент сохранён | Предмет сохранён |
| [`items.toast.sync_child_location`](../frontend/locales/ru.json#L669) | Выбранный родительский элемент синхронизирует местоположения своих дочерних элементов со своим собственным. Местоположение было обновлено. | Для предмета выбрано то же место хранения, что и у родительского предмета: у него включена синхронизация. |
| [`locations.child_locations`](../frontend/locales/ru.json#L717) | Вложенные локации | Вложенные места хранения |
| [`locations.location_items_delete_confirm`](../frontend/locales/ru.json#L721) | Вы уверены, что хотите удалить это местоположение и все его элементы? Это действие нельзя отменить. | Удалить это место хранения? Предметы и вложенные места хранения сохранятся, но больше не будут привязаны к этому месту. |
| [`locations.no_results`](../frontend/locales/ru.json#L722) | Локаций не найдено | Места хранения не найдены |
| [`locations.toast.failed_delete_location`](../frontend/locales/ru.json#L725) | Не удалось удалить местоположение | Не удалось удалить место хранения |
| [`locations.toast.failed_load_location`](../frontend/locales/ru.json#L726) | Не удалось загрузить местоположение | Не удалось загрузить место хранения |
| [`locations.toast.failed_update_location`](../frontend/locales/ru.json#L727) | Не удалось обновить местоположение | Не удалось обновить место хранения |
| [`locations.toast.location_deleted`](../frontend/locales/ru.json#L728) | Местоположение удалено | Место хранения удалено |
| [`locations.toast.location_updated`](../frontend/locales/ru.json#L729) | Местоположение обновлено | Место хранения обновлено |
| [`locations.update_location`](../frontend/locales/ru.json#L731) | Обновить локацию | Изменить место хранения |
| [`menu.create_item`](../frontend/locales/ru.json#L770) | Элемент | Предмет |
| [`menu.create_location`](../frontend/locales/ru.json#L771) | Местоположение | Место хранения |
| [`menu.locations`](../frontend/locales/ru.json#L774) | Локации | Места хранения |
| [`profile.group_settings`](../frontend/locales/ru.json#L815) | Настройки группы | Настройки коллекции |
| [`profile.group_settings_sub`](../frontend/locales/ru.json#L816) | Настройки общей группы. Для применения изменений возможно потребуется перезагрузить страницу. | Настройки действуют для всей коллекции. Чтобы увидеть изменения, может потребоваться обновить страницу. |
| [`profile.toast.failed_update_group`](../frontend/locales/ru.json#L849) | Не удалось обновить группу | Не удалось сохранить настройки коллекции |
| [`profile.toast.group_updated`](../frontend/locales/ru.json#L851) | Группа обновлена | Настройки коллекции сохранены |
| [`profile.update_group`](../frontend/locales/ru.json#L855) | Обновить группу | Сохранить настройки |
| [`reports.label_generator.asset_end`](../frontend/locales/ru.json#L863) | Конечный ID актива | Последний инвентарный номер |
| [`reports.label_generator.asset_start`](../frontend/locales/ru.json#L864) | Начальный ID актива | Первый инвентарный номер |
| [`reports.label_generator.print_location_row`](../frontend/locales/ru.json#L881) | Печать местоположения | Печатать место хранения |
| [`reports.label_generator.skip_first_labels`](../frontend/locales/ru.json#L890) | Пропустить первые метки | Пропустить первые этикетки |
| [`scanner_ar.child_items`](../frontend/locales/ru.json#L915) | {count, plural, one {дочерний предмет} few {дочерних предмета} other {дочерних предметов}} | {count, plural, one {вложенный предмет} few {вложенных предмета} many {вложенных предметов} other {вложенного предмета}} |
| [`scanner_ar.children`](../frontend/locales/ru.json#L916) | {count, plural, one {вложенная локация} few {вложенные локации} other {вложенных локаций}} | {count, plural, one {вложенное место хранения} few {вложенных места хранения} many {вложенных мест хранения} other {вложенного места хранения}} |
| [`scanner_ar.not_found`](../frontend/locales/ru.json#L920) | Вещь не найдена | Предмет не найден |
| [`tools.actions_set.ensure_ids`](../frontend/locales/ru.json#L947) | Проверить ID активов | Присвоить недостающие инвентарные номера |
| [`tools.actions_set.ensure_ids_button`](../frontend/locales/ru.json#L948) | Проверить ID активов | Присвоить номера |
| [`tools.actions_set.ensure_ids_confirm`](../frontend/locales/ru.json#L949) | Вы уверены, что хотите убедиться, что все активы имеют ID? Это может занять некоторое время и не может быть отменено. | Присвоить номера предметам без инвентарного номера? Это может занять некоторое время. Действие нельзя отменить. |
| [`tools.actions_set.ensure_ids_sub`](../frontend/locales/ru.json#L950) | Гарантирует, что все вещи в вашем инвентаре будут иметь корректное поле asset_id. Это производится при помощи поиска самого большого текущего значения поля asset_id в базе данных и применяет ко всем вещам новые значения, где они не были установлены в поле asset_id. Это производится в порядке сортировки по полю created_at. | Предметы, у которых нет инвентарного номера, получат новые номера в порядке их добавления. Нумерация продолжится с наибольшего существующего номера. |
| [`tools.actions_set.ensure_import_refs`](../frontend/locales/ru.json#L951) | Проверка ссылок импорта | Заполнить недостающие идентификаторы импорта |
| [`tools.actions_set.ensure_import_refs_button`](../frontend/locales/ru.json#L952) | Сгенерировать ссылки импорта | Заполнить идентификаторы импорта |
| [`tools.actions_set.ensure_import_refs_sub`](../frontend/locales/ru.json#L953) | Гарантирует, что все вещи в Вашем инвентаре имеют корректное поле import_ref. Это производится при помощи генерации строки из 8 случайных символов для каждой вещи, где поле import_ref не заполнено. | Для каждого предмета без значения import_ref будет создан идентификатор из 8 случайных символов. |
| [`tools.actions_set.wipe_inventory_locations`](../frontend/locales/ru.json#L961) | Также удалить все местоположения | Также удалить все места хранения |
| [`tools.backups_set.restore_sub`](../frontend/locales/ru.json#L983) | Загрузите ZIP-архив резервной копии для заполнения этой коллекции. В ней пока не должно быть предметов — стандартные локации и метки будут автоматически удалены перед восстановлением. | Загрузите ZIP-архив в коллекцию без предметов. Перед восстановлением стандартные места хранения и метки будут удалены. |
| [`tools.demo_mode_error.wipe_inventory`](../frontend/locales/ru.json#L993) | Пока Homebox находится в демонстрационном режиме данные инвентаря, меток, местоположений и записей о техническом обслуживании не могут быть удалены. Пожалуйста, убедитесь, что демонстрационный режим выключен, и повторите попытку. | В демонстрационном режиме нельзя удалять предметы, метки, места хранения и записи об обслуживании. |
| [`tools.import_export_set.import_ref_confirm`](../frontend/locales/ru.json#L1002) | Вы уверены, что хотите убедиться, что все активы имеют import_ref? Это может занять некоторое время и не может быть отменено. | Заполнить недостающие идентификаторы импорта (import_ref)? Это может занять некоторое время. Действие нельзя отменить. |
| [`tools.reports_set.asset_labels`](../frontend/locales/ru.json#L1008) | Инвентарные метки | Инвентарные этикетки |
| [`tools.reports_set.asset_labels_button`](../frontend/locales/ru.json#L1009) | Генератор меток | Генератор этикеток |
| [`tools.reports_set.asset_labels_sub`](../frontend/locales/ru.json#L1010) | Генерирует PDF с метками для диапазона ID активов. Отсутствует привязка к Вашему инвентарю, так что вы можете напечатать метки заранее и применить их к вашему инвентарю позже. | Создайте PDF с этикетками для диапазона инвентарных номеров. Этикетки можно напечатать заранее, даже если предметов с этими номерами ещё нет. |
| [`tools.toast.failed_ensure_ids`](../frontend/locales/ru.json#L1024) | Не удалось сгенерировать ID активов. | Не удалось присвоить инвентарные номера. |
| [`tools.toast.failed_ensure_import_refs`](../frontend/locales/ru.json#L1025) | Не удалось сгенерировать ссылки импорта. | Не удалось заполнить идентификаторы импорта. |
| [`tools.toast.restore_requires_empty`](../frontend/locales/ru.json#L1030) | Восстановление требует пустой коллекции без предметов. Переключитесь на новую коллекцию (стандартные локации и метки допускаются) и повторите попытку. | Для восстановления нужна коллекция без предметов. Переключитесь на такую коллекцию и повторите попытку. Стандартные места хранения и метки допустимы. |
| [`tools.toast.restore_started`](../frontend/locales/ru.json#L1031) | Восстановление начато — обновите страницу через некоторое время, чтобы увидеть импортированные элементы. | Восстановление началось. Чтобы увидеть импортированные предметы, обновите страницу через некоторое время. |

## Исправить смысл, грамматику и стиль — 139

| Ключ | Текущий RU | Предлагаемый RU |
| --- | --- | --- |
| [`api.errors.commercial.attachmentLimitReached`](../frontend/locales/ru.json#L1039) | Достигнут общий лимит вложений. Удалите ненужные вложения, чтобы освободить место, или обратитесь к владельцу коллекции. | Достигнут общий лимит объёма вложений по всем коллекциям владельца. Удалите ненужные вложения или попросите владельца освободить место. |
| [`api.errors.commercial.collectionSlotLimitReached`](../frontend/locales/ru.json#L1040) | Достигнут лимит коллекций. Удалите существующую коллекцию, чтобы создать новую. | Достигнут лимит коллекций. Чтобы освободить место для новой, удалите одну из своих коллекций и дождитесь завершения удаления. |
| [`api.errors.commercial.collectionUnavailable`](../frontend/locales/ru.json#L1041) | Обычная работа сейчас недоступна. Обновите страницу или попросите владельца коллекции проверить коммерческий статус. | Действие сейчас недоступно. Обновите страницу или обратитесь к владельцу коллекции. |
| [`api.errors.commercial.itemLimitReached`](../frontend/locales/ru.json#L1038) | Достигнут общий лимит предметов. Удалите ненужные предметы, чтобы освободить место, или обратитесь к владельцу коллекции. | Достигнут общий лимит предметов по всем коллекциям владельца. Удалите ненужные предметы или попросите владельца освободить место. |
| [`collection.delete_confirm`](../frontend/locales/ru.json#L6) | Вы уверены, что хотите удалить коллекцию? Это потом нельзя будет отменить. | Удалить коллекцию? Это действие нельзя отменить. |
| [`collection.invite_token_warning`](../frontend/locales/ru.json#L11) | Токены-приглашения показываются только один раз. Скопируйте ссылку сейчас; вы не сможете вновь её увидеть после того, как покинете или обновите эту страницу. | Ссылка-приглашение показывается один раз. Скопируйте её сейчас: после ухода со страницы или её обновления ссылка больше не будет видна. |
| [`collection.no_collections.message`](../frontend/locales/ru.json#L32) | Похоже у вас нет прав для управления коллекцией. Создайте новую коллекцию для своих предметов или присоединяйтесь к той, в которую вас пригласили. | У вас пока нет коллекций. Создайте коллекцию или примите приглашение. |
| [`collection.remaining_uses`](../frontend/locales/ru.json#L36) | Оставшееся количество использований | Осталось использований |
| [`components.app.import_dialog.change_warning`](../frontend/locales/ru.json#L55) | Изменено поведение для импортов с существующими import_ref. Если в CSV-файле присутствует import_ref, <br>то элемент будет обновлен значениями из CSV-файла. | Если значение HB.import_ref в строке совпадает с идентификатором записи в этой коллекции, импорт обновит эту запись. Иначе будет создана новая запись. |
| [`components.app.import_dialog.title`](../frontend/locales/ru.json#L57) | Импорт CSV файла | Импорт из CSV или TSV |
| [`components.app.outdated.new_version_available_link`](../frontend/locales/ru.json#L69) | Показать комментарии к версии | Посмотреть список изменений |
| [`components.collection.create_modal.toast.already_creating`](../frontend/locales/ru.json#L77) | Коллекция уже создана | Коллекция уже создаётся |
| [`components.collection.create_modal.toast.please_enter_name`](../frontend/locales/ru.json#L80) | Пожалуйста, введите название для коллекции | Введите название коллекции |
| [`components.collection.invite_create_modal.toast.invalid_expiry_past`](../frontend/locales/ru.json#L86) | Срок действия не может быть в прошлом. | Укажите дату и время в будущем. |
| [`components.collection.join_modal.toast.already_joining`](../frontend/locales/ru.json#L97) | Вы уже присоединились к этой коллекции | Присоединение к коллекции уже выполняется |
| [`components.entity.create_modal.entity_description`](../frontend/locales/ru.json#L124) | Описание {type} | Описание |
| [`components.entity.create_modal.entity_name`](../frontend/locales/ru.json#L125) | Название {type} | Название |
| [`components.entity.create_modal.entity_photo`](../frontend/locales/ru.json#L126) | {type} Фото 📷 | Фото 📷 |
| [`components.entity.create_modal.entity_quantity`](../frontend/locales/ru.json#L127) | Количество {type} | Количество |
| [`components.entity.create_modal.set_as_primary_photo`](../frontend/locales/ru.json#L133) | Сделать {isPrimary, select, true {не} false {} other {}}основным фото | {isPrimary, select, true {Снять отметку «Основное фото»} false {Сделать основным фото} other {Сделать основным фото}} |
| [`components.entity.create_modal.toast.already_creating`](../frontend/locales/ru.json#L135) | {type} уже создаётся | Создание уже выполняется |
| [`components.entity.create_modal.toast.create_failed`](../frontend/locales/ru.json#L136) | Не удалось создать {type} | Не удалось создать запись |
| [`components.entity.create_modal.toast.create_success`](../frontend/locales/ru.json#L137) | {type} создан | Запись создана |
| [`components.entity.create_modal.toast.uploading_photos`](../frontend/locales/ru.json#L147) | {count, plural, =0 {Нет фотографий для загрузки} =1 {Загружается 1 фотография…} other {Загружается {count} фотографий…}} | {count, plural, =0 {Нет фотографий для загрузки} one {Загружается # фотография…} few {Загружаются # фотографии…} many {Загружается # фотографий…} other {Загружается # фотографии…}} |
| [`components.entity.create_modal.upload_photos`](../frontend/locales/ru.json#L149) | Загрузить Фотографии | Загрузить фотографии |
| [`components.entity.create_modal.uploaded`](../frontend/locales/ru.json#L150) | Загруженные Фотографии | Загруженные фотографии |
| [`components.entityTypes.confirm.delete_entity_type`](../frontend/locales/ru.json#L170) | Вы уверены что хотите удалить "{name}"? | Удалить тип «{name}»? |
| [`components.item.view.table.dropdown.toggle_expand`](../frontend/locales/ru.json#L318) | Развернуть/Свернуть | Развернуть или свернуть |
| [`components.item.view.table.selected_rows`](../frontend/locales/ru.json#L326) | {selected} из {total} строк выбрано. | Выбрано: {selected} из {total} |
| [`components.tag.create_modal.tag_name`](../frontend/locales/ru.json#L359) | Имя метки | Название метки |
| [`components.tag.create_modal.toast.already_creating`](../frontend/locales/ru.json#L363) | Метка уже создана | Метка уже создаётся |
| [`components.tag.create_modal.toast.create_failed`](../frontend/locales/ru.json#L364) | Невозможно создать метку | Не удалось создать метку |
| [`components.tag.create_modal.toast.tag_name_too_long`](../frontend/locales/ru.json#L366) | Имя метки не может быть длиннее 50-ти символов | Название метки — не более 50 символов |
| [`components.tag.selector.select_tags`](../frontend/locales/ru.json#L372) | Выбрать метку | Выбрать метки |
| [`components.template.detail.default_values`](../frontend/locales/ru.json#L387) | Значение по умолчанию | Значения по умолчанию |
| [`components.template.edit_modal.title`](../frontend/locales/ru.json#L391) | Редактировать Шаблон | Редактировать шаблон |
| [`components.template.form.custom_fields`](../frontend/locales/ru.json#L395) | Пользовательские Поля | Пользовательские поля |
| [`components.template.form.no_custom_fields`](../frontend/locales/ru.json#L406) | Пользовательские поля отсутствуют. | Пользовательских полей пока нет. |
| [`components.template.save_as_template`](../frontend/locales/ru.json#L411) | Сохранить как Шаблон | Сохранить как шаблон |
| [`components.template.toast.applied`](../frontend/locales/ru.json#L421) | Шаблон "{name}" применён | Шаблон «{name}» применён |
| [`components.template.toast.duplicated`](../frontend/locales/ru.json#L427) | "{name}" - созданная копия шаблона | Создана копия шаблона «{name}» |
| [`components.template.toast.load_failed`](../frontend/locales/ru.json#L428) | Не удалось загрузить детали шаблона | Не удалось загрузить данные шаблона |
| [`components.template.toast.saved_as_template`](../frontend/locales/ru.json#L429) | Предмет сохранен как шаблон "{name}" | Предмет сохранён как шаблон «{name}» |
| [`components.template.toast.updated`](../frontend/locales/ru.json#L431) | Шаблон обновлен | Шаблон обновлён |
| [`errors.api_failure`](../frontend/locales/ru.json#L437) | Ошибка вызова API Backend-сервера:  | Ошибка запроса к серверу:  |
| [`global.github`](../frontend/locales/ru.json#L464) | Github-репозиторий проекта | Репозиторий проекта на GitHub |
| [`global.name`](../frontend/locales/ru.json#L473) | Имя | «Имя» в профиле; «Название» для коллекции, поля и канала уведомлений. Разнести по ключам там, где подпись обозначает название. |
| [`global.return_home`](../frontend/locales/ru.json#L480) | Вернуться домой | На главную |
| [`global.select`](../frontend/locales/ru.json#L483) | Выбрать... | Выбрать… |
| [`global.show_more`](../frontend/locales/ru.json#L485) | Больше | Показать ещё |
| [`home.quick_statistics`](../frontend/locales/ru.json#L499) | Быстрая статистика | Сводка |
| [`index.back_to_login`](../frontend/locales/ru.json#L509) | Вернуться ко входу | Вернуться на страницу входа |
| [`index.forgot_password_check_email`](../frontend/locales/ru.json#L513) | Если этот адрес электронной почты привязан к учетной записи, ссылка для сброса пароля уже отправлена. Срок действия ссылки — один час. | Если на этот адрес зарегистрирован аккаунт, мы отправили ссылку для сброса пароля. Она действует один час. |
| [`index.forgot_password_subtitle`](../frontend/locales/ru.json#L515) | Введите адрес электронной почты, привязанный к вашей учетной записи, и мы отправим вам ссылку для сброса пароля. | Введите адрес электронной почты, указанный при регистрации. Мы отправим на него ссылку для сброса пароля. |
| [`index.reset_password_invalid`](../frontend/locales/ru.json#L522) | Эта ссылка для сброса пароля недействительна или срок ее действия истек. Запросите новую. | Ссылка для сброса пароля недействительна или срок её действия истёк. Запросите новую. |
| [`index.reset_password_missing_token`](../frontend/locales/ru.json#L523) | Отсутствует токен сброса. Откройте ссылку из письма еще раз или запросите новую. | Не удалось открыть ссылку для сброса пароля. Откройте её из письма ещё раз или запросите новую. |
| [`index.set_email`](../frontend/locales/ru.json#L528) | Какой у вас адрес электронной почты? | Адрес электронной почты |
| [`index.set_name`](../frontend/locales/ru.json#L529) | Как вас зовут? | Имя |
| [`index.set_password`](../frontend/locales/ru.json#L530) | Установите пароль | Пароль |
| [`index.tagline`](../frontend/locales/ru.json#L531) | Отслеживайте, упорядочивайте и управляйте своими вещами. | Ведите учёт вещей и легко находите, где они хранятся. |
| [`index.title`](../frontend/locales/ru.json#L532) | Организуйте и отметьте свои вещи | Домашний инвентарь |
| [`index.toast.invalid_email_password`](../frontend/locales/ru.json#L535) | Неверный email или пароль | Неверный адрес электронной почты или пароль |
| [`index.toast.oidc_access_denied`](../frontend/locales/ru.json#L537) | Доступ запрещен: ваша учетная запись не имеет необходимой роли/членства в группе | У вашего аккаунта нет доступа. Обратитесь в поддержку. |
| [`index.toast.oidc_auth_failed`](../frontend/locales/ru.json#L538) | Ошибка OIDC аутентификации | Не удалось войти через внешний аккаунт. Попробуйте ещё раз. |
| [`index.toast.oidc_security_error`](../frontend/locales/ru.json#L541) | Ошибка безопасности OIDC - возможная атака CSRF | Не удалось безопасно завершить вход. Начните вход заново. |
| [`index.toast.oidc_session_expired`](../frontend/locales/ru.json#L542) | OIDC сессия истекла | Сеанс входа истёк. Войдите снова. |
| [`index.toast.oidc_token_expired`](../frontend/locales/ru.json#L543) | OIDC токен истек | Срок действия токена OIDC истёк. Войдите снова. |
| [`items.custom_fields`](../frontend/locales/ru.json#L559) | Настраиваемые поля | Пользовательские поля |
| [`items.duplicate.custom_prefix`](../frontend/locales/ru.json#L569) | Копировать префикс | Префикс названия копии |
| [`items.duplicate.enable_custom_prefix`](../frontend/locales/ru.json#L570) | Включить пользовательский префикс | Использовать свой префикс |
| [`items.edit.edit_attachment_dialog.primary_photo_sub`](../frontend/locales/ru.json#L583) | Эта функция доступна только для фотографий. Только одно фото может быть основным. Если вы выберете эту опцию, текущее основное фото, если таковое имеется, будет отменено. | У предмета может быть только одно основное фото. Если выбрать это фото, оно заменит текущее основное. |
| [`items.edit_details`](../frontend/locales/ru.json#L589) | Редактирование деталей | Изменить данные |
| [`items.field_selector`](../frontend/locales/ru.json#L591) | Поле выбора | Фильтр по полю |
| [`items.negate_tags`](../frontend/locales/ru.json#L605) | Отменить выбор меток | Исключить предметы с выбранными метками |
| [`items.results`](../frontend/locales/ru.json#L628) | { total } Результатов | Найдено: {total} |
| [`items.show_empty`](../frontend/locales/ru.json#L633) | Показать пустующие | Показывать пустые разделы и поля |
| [`items.tip_1`](../frontend/locales/ru.json#L639) | При фильтрации по местоположению и меткам используется логический оператор «ИЛИ». Если выбрано несколько фильтров, то для срабатывания<br> достаточно лишь одного совпадения. | По умолчанию для совпадения достаточно любой из выбранных меток. Можно потребовать все выбранные метки или исключить предметы с этими метками. Если выбрано несколько мест хранения, достаточно совпадения с одним из них. |
| [`items.tip_3`](../frontend/locales/ru.json#L641) | Фильтры по полю используют операцию «ИЛИ». Если выбрано несколько фильтров, для совпадения<br> требуется только один. | Если выбрано несколько условий по полям, достаточно совпадения с одним из них. |
| [`items.tips_sub`](../frontend/locales/ru.json#L643) | Поисковые подсказки | Как пользоваться поиском |
| [`items.updated_at`](../frontend/locales/ru.json#L671) | Обновлено в | Обновлено |
| [`maintenance.filter.both`](../frontend/locales/ru.json#L735) | Оба | Все записи |
| [`maintenance.list.duplicate`](../frontend/locales/ru.json#L743) | Дубликат | Создать копию |
| [`maintenance.list.new`](../frontend/locales/ru.json#L745) | Новое | Новая запись |
| [`maintenance.monthly_average`](../frontend/locales/ru.json#L759) | Среднемесячный показатель | Средняя стоимость записи — [расчёт](../frontend/components/Maintenance/ListView.vue#L56-L85) делит общую стоимость на число записей, а не на число месяцев. |
| [`profile.currency_format`](../frontend/locales/ru.json#L806) | Формат валюты | Валюта коллекции |
| [`profile.delete_account_confirm`](../frontend/locales/ru.json#L809) | Вы уверены, что хотите удалить свою учётную запись? Если вы последний участник в группе, все ваши данные будут удалены. Это действие нельзя отменить. | Удалить аккаунт? Это действие нельзя отменить. Если вы последний участник коллекции, её данные будут удалены. |
| [`profile.delete_notifier_confirm`](../frontend/locales/ru.json#L811) | Вы уверены, что хотите удалить этот уведомитель? | Удалить этот канал уведомлений? |
| [`profile.moved_notice_body`](../frontend/locales/ru.json#L820) | Настройки приглашений, валюты и уведомлений были перемещены на страницу коллекций. | Настройки приглашений, валюты и уведомлений находятся в настройках коллекции. |
| [`profile.moved_notice_description`](../frontend/locales/ru.json#L821) | Теперь этими настройками необходимо управлять в настройках конкретной коллекции. | Выберите нужную коллекцию, чтобы изменить её настройки. |
| [`profile.moved_notice_link_invites`](../frontend/locales/ru.json#L822) | Коды-приглашения для коллекции | Приглашения |
| [`profile.moved_notice_link_notifiers`](../frontend/locales/ru.json#L823) | Настройки уведомлений коллекции | Уведомления |
| [`profile.moved_notice_link_settings`](../frontend/locales/ru.json#L824) | Настройки валюты для коллекции | Валюта коллекции |
| [`profile.moved_notice_title`](../frontend/locales/ru.json#L825) | Ищите настройки уведомлений, приглашений, валюты? | Где найти настройки коллекции |
| [`profile.no_override`](../frontend/locales/ru.json#L829) | Без переопределения | По умолчанию |
| [`profile.notifier_modal`](../frontend/locales/ru.json#L830) | { type, select, true {Изменить} false {Создать} other {Другой}} уведомитель | {type, select, true {Изменить канал уведомлений} false {Добавить канал уведомлений} other {Канал уведомлений}} |
| [`profile.notifiers`](../frontend/locales/ru.json#L831) | Уведомители | Каналы уведомлений |
| [`profile.override_locale`](../frontend/locales/ru.json#L833) | Переопределить язык даты и валюты | Региональный формат дат и валюты |
| [`profile.test`](../frontend/locales/ru.json#L834) | Тест | Отправить тестовое уведомление |
| [`profile.theme_settings_sub`](../frontend/locales/ru.json#L836) | Настройки темы хранятся в локальном хранилище браузера. Вы можете изменить тему в любое время. Если у вас<br> не удается установить тему, попробуйте перезапустить браузер. | Настройки темы сохраняются в этом браузере. Если тема не меняется, обновите страницу. |
| [`profile.toast.failed_create_notifier`](../frontend/locales/ru.json#L844) | Не удалось создать уведомитель. | Не удалось добавить канал уведомлений. |
| [`profile.toast.failed_delete_notifier`](../frontend/locales/ru.json#L846) | Не удалось удалить уведомитель. | Не удалось удалить канал уведомлений. |
| [`profile.toast.failed_test_notifier`](../frontend/locales/ru.json#L848) | Не удалось протестировать уведомитель. | Не удалось отправить тестовое уведомление. |
| [`profile.toast.failed_update_notifier`](../frontend/locales/ru.json#L850) | Не удалось обновить уведомитель. | Не удалось сохранить настройки канала уведомлений. |
| [`profile.toast.notifier_test_success`](../frontend/locales/ru.json#L852) | Тест уведомителя выполнен успешно. | Тестовое уведомление отправлено. |
| [`profile.user_profile_sub`](../frontend/locales/ru.json#L859) | Приглашайте пользователей и управляйте своим аккаунтом. | Управляйте аккаунтом и настройками интерфейса. |
| [`reports.label_generator.instruction_1`](../frontend/locales/ru.json#L869) | Генератор этикеток Home Box помогает печатать наклейки для инвентаризации имущества в вашем Home Box. Вы можете заранее<br>распечатать все необходимые этикетки и, в дальнейшем, использовать их по мере необходимости | Подготовьте и напечатайте этикетки для предметов. Их можно распечатать заранее. |
| [`reports.label_generator.instruction_2`](../frontend/locales/ru.json#L870) | Этикетка содержит QR-код с URL-ссылкой на тот или иной предмет и его инвентарный номер. Если вы отключили<br> инвентарные номера в настройках Home Box - вы всё равно cможете использовать этот инструмент, но инвентарные номера не будут связаны с конкретными предметами | На этикетке есть инвентарный номер и QR-код со ссылкой на предмет. Если инвентарные номера отключены, напечатанные номера не будут связаны с предметами. |
| [`reports.label_generator.measure_type`](../frontend/locales/ru.json#L874) | Тип измерения | Единица измерения |
| [`reports.label_generator.replace_homebox_behavior`](../frontend/locales/ru.json#L883) | Правила текстовой замены "HomeBox" | Текст в строке бренда |
| [`reports.label_generator.replace_homebox_behavior_always_replace`](../frontend/locales/ru.json#L884) | Всегда заменять "Home Box" | Всегда подставлять заданный текст |
| [`reports.label_generator.replace_homebox_behavior_item_no_location`](../frontend/locales/ru.json#L885) | Заменить на "Home Box", если у предмета не указано местоположение | Подставлять заданный текст, если не указано место хранения |
| [`reports.label_generator.replace_homebox_behavior_item_no_name`](../frontend/locales/ru.json#L886) | Заменить на "Home Box", если не указано название | Подставлять заданный текст, если не указано название предмета |
| [`reports.label_generator.replace_homebox_behavior_item_no_name_no_location`](../frontend/locales/ru.json#L887) | Заменить на "Home Box", если у предмета не указано местоположение и наименование | Подставлять заданный текст, если не указаны ни название, ни место хранения |
| [`reports.label_generator.replace_homebox_behavior_show_homebox`](../frontend/locales/ru.json#L888) | Отобразить "HomeBox" | Показывать название сервиса |
| [`reports.label_generator.replace_homebox_text`](../frontend/locales/ru.json#L889) | Заменяющий текст | Текст для подстановки |
| [`reports.label_generator.tip_2`](../frontend/locales/ru.json#L892) | Если вы настраиваете параметры своих этикеток - учтите, размеры указаны в дюймах. В моём случае, для этикеток типа 5260, я обнаружил,<br> что размеры, используемые в их шаблоне, не соответствовали тому, что было необходимо для печати внутри блоков.<br> '&lt;b&gt;Будьте готовы к тому, что придётся использовать метод проб и ошибок.&lt;/b&gt;' | При настройке макета учитывайте, что размеры указаны в дюймах. Если этикетки не совпадают с разметкой листа, уточните размеры и проверьте печать ещё раз. |
| [`scanner.permission_denied`](../frontend/locales/ru.json#L907) | Доступ к камере запрещён, пожалуйста, разрешите доступ к камере в настройках браузера | Нет доступа к камере. Разрешите доступ в настройках браузера. |
| [`scanner_ar.more`](../frontend/locales/ru.json#L919) | больше | «Ещё {count}» — выводить целиком с числом вместо добавления слова после `+N`. |
| [`scanner_ar.title`](../frontend/locales/ru.json#L925) | Сканер AR | AR-сканер |
| [`scanner_ar.unsupported`](../frontend/locales/ru.json#L926) | Сканирование AR не доступно в этом браузере | AR-сканирование недоступно в этом браузере |
| [`tags.tag_delete_confirm`](../frontend/locales/ru.json#L930) | Вы действительно хотите удалить эти метки? Это потом нельзя будет отменить. | Удалить эту метку? Это действие нельзя отменить. |
| [`tools.actions_set.zero_datetimes`](../frontend/locales/ru.json#L966) | Сбросить даты | Сбросить время в датах |
| [`tools.actions_set.zero_datetimes_button`](../frontend/locales/ru.json#L967) | Сбросить даты | Сбросить время |
| [`tools.actions_set.zero_datetimes_confirm`](../frontend/locales/ru.json#L968) | Вы уверены, что хотите сбросить все значения даты и времени? Это может занять некоторое время и не может быть отменено. | Сбросить время в сохранённых датах? Это действие нельзя отменить. |
| [`tools.actions_set.zero_datetimes_sub`](../frontend/locales/ru.json#L969) | Сбрасывает значение полей даты и времени на начало даты в полном наборе. Это исправляет ошибку, когда сохранение значений времени на ранних этапах разработки сайта приводило к ошибке в точном отображении дат '&lt;a class="link" href="https://github.com/hay-kot/homebox/issues/236" target="_blank"&gt;'Посмотреть Issue #236 подробнее.'&lt;/a&gt;' | Устанавливает время в полях даты и времени на начало дня, чтобы исправить некорректное отображение дат. |
| [`tools.backups_set.create_sub`](../frontend/locales/ru.json#L976) | Создает ZIP-архив, содержащий все объекты, теги, пользовательские поля, вложения и записи о техническом обслуживании из этой коллекции. Задача выполняется в фоновом режиме; готовая копия появится в таблице ниже. | Создаёт ZIP-архив с предметами, местами хранения, метками, пользовательскими полями, вложениями и записями об обслуживании. Когда архив будет готов, он появится в таблице. |
| [`tools.backups_sub`](../frontend/locales/ru.json#L991) | Экспортируйте всю вашу коллекцию — сущности, метки, вложения и метаданные — в переносимый ZIP-архив. Этот архив можно восстановить в новую пустую коллекцию на этом или другом сервере. | Скачайте ZIP-архив коллекции с предметами, местами хранения, метками, вложениями и другими данными. Архив можно восстановить в пустой коллекции на этом или другом сервере, где доступно восстановление. |
| [`tools.import_export`](../frontend/locales/ru.json#L995) | Импорт/Экспорт | Импорт и экспорт |
| [`tools.import_export_set.export_sub`](../frontend/locales/ru.json#L999) | Экспортирует файл в стандартном CSV формате для Homebox. Это экспортирует все Ваши вещи из Вашего инвентаря. | Скачайте данные инвентаря в формате CSV. Вложения в файл не входят. |
| [`tools.import_export_set.import_sub`](../frontend/locales/ru.json#L1003) | Импортировать стандартный CSV формат в Homebox. Без колонки '&lt;code&gt;'HB.import_ref'&lt;/code&gt;' , это '&lt;b&gt;'не'&lt;/b&gt;' перезапишет какую либо существующую вещь в вашем инвентаре, только добавит новые вещи. Строки с колонкой '&lt;code&gt;'HB.import_ref'&lt;/code&gt;' будут объеденены с существующими вещами с теми же import_ref, если такие существуют. | Импортируйте файл в поддерживаемом формате. Если значение HB.import_ref в строке совпадает с идентификатором записи в этой коллекции, импорт обновит эту запись. Иначе будет создана новая запись. |
| [`tools.import_export_sub`](../frontend/locales/ru.json#L1005) | Импортировать или экспортировать ваш инвентарь в или из CSV файла. Это полезно при миграции вашего инвентаря в новый экземпляр Homebox. | Перенесите данные инвентаря с помощью CSV-файла. |
| [`tools.reports`](../frontend/locales/ru.json#L1006) | Отчеты | Отчёты |
| [`tools.reports_set.bill_of_materials`](../frontend/locales/ru.json#L1011) | Ведомость материалов | Сводка по инвентарю |
| [`tools.reports_set.bill_of_materials_button`](../frontend/locales/ru.json#L1012) | Сгенерировать список запчастей | Скачать сводку (CSV) |
| [`tools.reports_set.bill_of_materials_sub`](../frontend/locales/ru.json#L1013) | Генерирует CSV файл (значения, разделенные запятой), который может быть импортирован в приложении электронных таблиц. Это сводка вашего инвентаря с базовой информацией о вещах и их цене. | Скачайте основные сведения о предметах и их стоимости в формате CSV для работы в электронных таблицах. |
| [`tools.reports_sub`](../frontend/locales/ru.json#L1015) | Создавайте различные отчеты для вашего инвентаря. | Создавайте отчёты по инвентарю. |
| [`tools.toast.asset_success`](../frontend/locales/ru.json#L1017) | {results} активов было обновлено. | Обновлено записей: {results}. |
| [`tools.toast.backup_queue_full`](../frontend/locales/ru.json#L1020) | Очередь выгрузок заполнена. Повторите попытку после завершения ожидающих копий. | Очередь выгрузок заполнена. Попробуйте создать архив позже. |
| [`tools.toast.wipe_inventory_success`](../frontend/locales/ru.json#L1032) | Данные инвентаризации очищены. { results } предметов удалено. | Инвентарь очищен. Удалено предметов: {results}. |

## Изменить вывод строки или стартовые данные — 40

Здесь одной правки `ru.json` недостаточно. Для стартовых данных варианты относятся к системным значениям; введённые пользователями названия не нужно переводить.

| Место в коде | Контекст | Сейчас | Предложение |
| --- | --- | --- | --- |
| [CreateModal.vue](../frontend/components/Entity/CreateModal.vue#L5) | Создание предмета или места хранения | Create | Создать |
| [Selector.vue](../frontend/components/Entity/Selector.vue#L7-L12) | Стандартный тип предмета | Item | Предмет |
| [Selector.vue](../frontend/components/Entity/Selector.vue#L7-L12) | Стандартный тип места хранения | Location | Место хранения |
| [index.vue](../frontend/pages/index.vue#L473-L480) | Кнопка внешнего входа | Sign in with OIDC | Войти через личный кабинет (согласовать название с поставщиком входа) |
| [index.vue](../frontend/pages/index.vue#L486-L507) | Информация о регистрации в SaaS | Регистрация отключена | Если регистрация доступна в личном кабинете: «Зарегистрируйтесь в личном кабинете»; иначе убрать подпись из этой ветки. |
| [no-collections.vue](../frontend/pages/no-collections.vue#L19-L43) | Пустой аккаунт в SaaS | Похоже у вас нет прав для управления коллекцией. Создайте новую коллекцию для своих предметов или присоединяйтесь к той, в которую вас пригласили. | У вас пока нет коллекций. Попросите владельца коллекции прислать вам приглашение. |
| [no-collections.vue](../frontend/pages/no-collections.vue#L30-L55) | Действия пустого SaaS-аккаунта | Создать новую коллекцию / Присоединиться к существующей коллекции | Показывать только действие, доступное в SaaS: например, «Открыть личный кабинет», если коллекции оформляются там. |
| [ConfirmPreparationModal.vue](../frontend/components/Collection/ConfirmPreparationModal.vue#L43-L53) | Ошибка подтверждения подготовленной коллекции | Не удалось присоединиться к коллекции | Не удалось подтвердить коллекцию. Проверьте ссылку или обратитесь в поддержку. |
| [profile.vue](../frontend/pages/profile.vue#L69-L76) | Подтверждение удаления аккаунта в SaaS | Вы уверены, что хотите удалить свою учётную запись? Если вы последний участник в группе, все ваши данные будут удалены. Это действие нельзя отменить. | Удалить аккаунт? Это действие нельзя отменить. |
| [profile.vue](../frontend/pages/profile.vue#L453-L476) | Подсказка в SaaS о переносе настроек | Ищите настройки уведомлений, приглашений, валюты? | Настройки коллекции. В SaaS показывать только доступные ссылки. |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L29-L50) | Заголовок блока CSV в SaaS | Импорт/Экспорт | Экспорт в CSV |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L29-L50) | Описание блока CSV в SaaS | Импортировать или экспортировать ваш инвентарь в или из CSV файла. Это полезно при миграции вашего инвентаря в новый экземпляр Homebox. | Скачайте данные инвентаря в формате CSV. Вложения в файл не входят. |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L53-L66) | Заголовок блока ZIP в SaaS | Резервное копирование и восстановление | Архив коллекции |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L53-L66) | Описание блока ZIP в SaaS | Экспортируйте всю вашу коллекцию — сущности, метки, вложения и метаданные — в переносимый ZIP-архив. Этот архив можно восстановить в новую пустую коллекцию на этом или другом сервере. | Создайте ZIP-архив коллекции с вложениями. Когда архив будет готов, его можно будет скачать здесь. |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L62-L66) | Заголовок действия для ZIP в SaaS | Создать резервную копию | Создать архив коллекции |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L62-L66) | Кнопка для ZIP в SaaS | Начать резервное копирование | Создать архив |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L84-L98) | Состояние архива | pending | В очереди |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L84-L98) | Состояние архива | running | Создаётся |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L84-L98) | Состояние архива | completed | Готов к скачиванию |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L84-L98) | Состояние архива | failed | Ошибка |
| [tools.vue](../frontend/pages/collection/index/tools.vue#L89-L95) | Ошибка создания архива в SaaS | Ошибка резервного копирования. Подробности см. в журналах сервера. | Не удалось создать архив. Попробуйте ещё раз позже. |
| [ImportDialog.vue](../frontend/components/App/ImportDialog.vue) | Кнопка отправки файла на импорт | Отправить | Импортировать |
| [index.vue](../frontend/pages/index.vue#L281-L332) | Название на экране входа | HomeBox | ThingAtlas, если это название утверждено для запуска |
| [label-generator.vue](../frontend/pages/reports/label-generator.vue#L280-L302) | Название, которое печатается на этикетке | HomeBox | Подставлять название сервиса из настроек продукта. |
| [label-generator.vue](../frontend/pages/reports/label-generator.vue#L410) | Заголовок генератора этикеток | HomeBox Генератор этикеток | Генератор этикеток |
| [index.vue](../frontend/pages/home/index.vue#L22) | Бренд в заголовках вкладок; пример — главная | HomeBox &#124; … | ThingAtlas &#124; …; проверить остальные заголовки вкладок |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Living Room | Гостиная |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Garage | Гараж |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Kitchen | Кухня |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Bedroom | Спальня |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Bathroom | Ванная |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Office | Кабинет |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Attic | Чердак |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Basement | Подвал |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Appliances | Бытовая техника |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | IOT | Умный дом |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Electronics | Электроника |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Servers | Серверы |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | General | Общее |
| [service_user_defaults.go](../backend/internal/core/services/service_user_defaults.go#L25-L74) | Стартовые данные; обсудить для новых коллекций | Important | Важное |
